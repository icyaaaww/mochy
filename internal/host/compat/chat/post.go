package chat

import (
	"context"
	"errors"
	"io"
	"iter"
	"net/http"
	"slices"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/host/compat/stream"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// maxBody bounds the chat body. The old limits on inline images summed to
// 10 MiB, about 13.3 MiB in base64; 20 MiB leaves room for the JSON and text
// around them.
const maxBody = 20 << 20

var errDraining = errors.New("service is restarting, retry shortly")

// The old texts of the RUN_ERROR a refused admission streams.
const (
	textRunActive    = "该会话正在运行，请等待完成或停止后再发送"
	textNothingToRun = "没有可继续的内容"
	textCancelled    = "run was cancelled"
	textInternal     = "服务端内部错误："
	codeForbidden    = "forbidden"
)

func (d *deps) chat(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rq, err := d.decode(r, w, p.Owner)
	if err == nil {
		d.start(w, r, p, rq)
		return
	}
	ie, ok := kit.AsInput(err)
	if !ok {
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	resp := map[string]string{"error": ie.Msg}
	if ie.Code != "" {
		resp["code"] = ie.Code
	}
	kit.JSON(w, http.StatusBadRequest, resp)
}

// decode reads the chat body and stores its images; a refused body or
// image is a kit.InputError.
func (d *deps) decode(r *http.Request, w http.ResponseWriter, owner kernel.OwnerID) (request, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return request{}, kit.BadInput(kit.CodeInvalidBody, "invalid request body: %v", err)
	}
	rq, err := parseRequest(body, owner)
	if err != nil || rq.images == nil {
		return rq, err
	}
	if rq.images.HasBinary() {
		if rq.sent, err = rq.images.Sent(); err != nil {
			return rq, err
		}
	}
	rq.message, err = rq.images.Message(r.Context(), d.images, owner)
	return rq, err
}

// start admits rq and follows the admitted run in the same response; a
// replayed admission attaches to the same run from its start. While the
// process drains, a user message is queued as a pending turn and answered
// with its 202 receipt, as the old server queued it: a wake run claims and
// delivers it, once. A continue, a regenerate and a branching send are
// refused as the old server did: only a plain send queues. A booting
// process answers normally (old startRun looked only at shuttingDown).
func (d *deps) start(w http.ResponseWriter, r *http.Request, p kernel.Principal, rq request) {
	draining := d.draining()
	if draining && (rq.cont || rq.regenerate || rq.branching()) {
		kit.Error(w, d.log, kit.CodeServiceUnavailable, errDraining)
		return
	}
	out, err := d.admitRequest(r.Context(), p, rq, draining)
	switch {
	case err != nil:
		d.refuse(w, r, err)
		return
	case out.Queued:
		d.receipt(w, r, p, out, rq)
		return
	}
	run, err := d.runs.Get(r.Context(), out.Run)
	if err != nil {
		d.log.ErrorContext(r.Context(), "compat/chat: read admitted run", "run", out.Run, "err", err)
		stream.WriteOnly(w, r, runevent.NewRunError(stream.CodeInternal, "internal error"))
		return
	}
	s := d.started(r.Context(), d.catalog(r.Context(), p.Owner), run, rq.runID)
	s.Subagents = d.subagents(p, out.Exec)
	stream.Serve(w, r, s, stream.Fresh(), d.follow(p, out.Exec))
}

// refuse answers a failed admission: 409 for a key reused with another
// request, 400 for content the server cannot store and for a refused image key or
// an image on a text model (old chatInputError), else a 200 stream holding
// only the RUN_ERROR the old client shows.
func (d *deps) refuse(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, rundomain.ErrIdempotencyConflict), errors.Is(err, runapp.ErrAdmitKeyTaken):
		kit.Error(w, d.log, kit.CodeRunConflict, err)
	case errors.Is(err, runapp.ErrUnsupportedContent):
		kit.JSON(w, http.StatusBadRequest, map[string]string{"code": kit.CodeUnsupportedPart, "error": err.Error()})
	default:
		if ie, ok := kit.ImageInput(err); ok {
			kit.JSON(w, http.StatusBadRequest, map[string]string{"code": ie.Code, "error": ie.Msg})
			return
		}
		stream.WriteOnly(w, r, d.runError(r.Context(), err))
	}
}

func (d *deps) runError(ctx context.Context, err error) runevent.Event {
	switch {
	case errors.Is(err, rundomain.ErrSlotBusy):
		return runevent.NewRunError("RUN_ACTIVE", textRunActive)
	case errors.Is(err, rundomain.ErrNotContinuable):
		return runevent.NewRunError("nothing_to_continue", textNothingToRun)
	case errors.Is(err, errInvalidThread), errors.Is(err, convdomain.ErrTreeNotFound):
		return runevent.NewRunError("invalid_thread", "invalid thread")
	case errors.Is(err, errInvalidSession), errors.Is(err, convdomain.ErrBranchDeleted):
		return runevent.NewRunError("invalid_session", "invalid session")
	case errors.Is(err, rundomain.ErrRunCancelled):
		return runevent.NewRunError(stream.CodeCancelled, textCancelled)
	case errors.Is(err, rundomain.ErrForbidden), errors.Is(err, convdomain.ErrForbidden),
		errors.Is(err, convdomain.ErrForkPointInvalid), errors.Is(err, envdomain.ErrForeignOwner):
		return runevent.NewRunError(codeForbidden, codeForbidden)
	case errors.Is(err, rundomain.ErrRegenerateNeedsBranch):
		return oldInternal(rundomain.ErrRegenerateNeedsBranch)
	case errors.Is(err, rundomain.ErrNoUserMessage):
		return oldInternal(rundomain.ErrNoUserMessage)
	}
	d.log.ErrorContext(ctx, "compat/chat: admission failed", "err", err)
	return runevent.NewRunError(stream.CodeInternal, "internal error")
}

// oldInternal is the RUN_ERROR of an error the old server had no code
// for: internal_error with its text.
func oldInternal(err error) runevent.Event {
	return runevent.NewRunError(stream.CodeInternal, textInternal+err.Error())
}

// queuedTurn is the old 202 body of a queued message: id is the inbox
// seq, submission_id the client's runId.
type queuedTurn struct {
	ThreadID     string              `json:"threadId"`
	SessionID    string              `json:"sessionId"`
	ID           int64               `json:"id"`
	Message      *msg.Message        `json:"message,omitempty"`
	SubmissionID string              `json:"submission_id"`
	Deliver      string              `json:"deliver"`
	Status       string              `json:"status"`
	Model        string              `json:"model,omitempty"`
	ImageParams  *kernel.ImageParams `json:"image_params,omitempty"`
}

// receipt answers 202 with the queued turn, a next_call turn under the
// request's key; its seq and message are read from the branch's pending item
// (falling back to rq.message once a run already took it).
func (d *deps) receipt(w http.ResponseWriter, r *http.Request, p kernel.Principal, out runapp.AdmitOutput, rq request) {
	q := queuedTurn{ThreadID: string(out.Tree), SessionID: string(out.Branch), Message: rq.message,
		SubmissionID: rq.runID, Deliver: string(inboxdomain.NextCall), Status: "pending"}
	items, err := d.queue.Do(r.Context(), p, out.Branch)
	if err != nil {
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	for _, it := range items {
		if string(it.Key()) == string(rq.key) {
			c := it.Content()
			q.ID = int64(it.Seq())
			q.Deliver = string(it.Delivery())
			q.Message = queuedReceiptMessage(c, rq.message)
			q.Model = c.Model
			q.ImageParams = c.ImageParams
			break
		}
	}
	q.Message = d.shownImages(r.Context(), p.Owner, q.Message)
	kit.JSON(w, http.StatusAccepted, q)
}

// shownImages is m with each stored image in the old wire shape, as the
// compat inbox lists a queued turn (kit.StoredImage): extra.s3_key and a
// signed url, never the server's internal blob reference. Inline images
// keep their bytes.
func (d *deps) shownImages(ctx context.Context, owner kernel.OwnerID, m *msg.Message) *msg.Message {
	if m == nil || len(m.UserInputMultiContent) == 0 {
		return m
	}
	var sign func(string) (string, error)
	if d.images != nil {
		sign = func(key string) (string, error) {
			s, err := d.images.Sign(ctx, owner, key)
			if err != nil {
				d.log.WarnContext(ctx, "compat/chat: sign image", "key", key, "err", err)
			}
			return s.URL, err
		}
	}
	out := *m
	out.UserInputMultiContent = slices.Clone(m.UserInputMultiContent)
	for i, p := range out.UserInputMultiContent {
		if p.Image == nil {
			continue
		}
		if key, ok := msg.InputBlobKey(p); ok {
			out.UserInputMultiContent[i].Image = kit.StoredImage(p.Image.MIMEType, key, sign)
			msg.ClearInputBlobKey(&out.UserInputMultiContent[i])
		}
	}
	return &out
}

// queuedReceiptMessage builds the 202 receipt's message from the persisted
// inbox item so a replayed submission reflects the stored image representation
// rather than a retry's newly uploaded or inline copy.
func queuedReceiptMessage(c inboxdomain.Content, fallback *msg.Message) *msg.Message {
	if len(c.Files) == 0 {
		return &msg.Message{Role: "user", Content: c.Text}
	}
	parts := make(wire.Parts, 0, len(c.Files)+1)
	if c.Text != "" {
		parts = append(parts, wire.Text{Text: c.Text})
	}
	for _, f := range c.Files {
		mime, key, data, ok := inboxdomain.ParseFile(f)
		if !ok {
			return fallback
		}
		parts = append(parts, wire.Image{Key: key, Mime: mime, Data: data})
	}
	m, err := msg.UserInput(parts)
	if err != nil {
		return fallback
	}
	return m
}

// catalog is the owner's model list RUN_STARTED names models from; a
// failed read names them by id.
func (d *deps) catalog(ctx context.Context, owner kernel.OwnerID) []modelapp.ModelEntry {
	entries, err := d.models.List(ctx, owner)
	if err != nil {
		d.log.WarnContext(ctx, "compat/chat: model list", "err", err)
	}
	return entries
}

// started is RUN_STARTED's metadata of run; runID is the client's id of it.
// The model is named by the client key the old frontend addresses it by,
// an unknown one by its id.
func (d *deps) started(ctx context.Context, models []modelapp.ModelEntry, run rundomain.Record, runID string) stream.Started {
	s := stream.Started{Thread: string(run.Tree), Run: runID, Session: string(run.Branch),
		Mode: string(run.Config.Mode), StartedAt: run.AdmittedAt, Sign: d.signer(run.Owner)}
	cfg, err := agentapp.DecodeRunConfig(run.Config.Body)
	if err != nil {
		d.log.WarnContext(ctx, "compat/chat: run config", "run", run.ID, "err", err)
		return s
	}
	s.Agent, s.AgentName, s.Model = string(cfg.Source.ID), cfg.Name, string(cfg.Model)
	if b, ok := agentdomain.FindBuiltin(cfg.Source.ID); ok {
		s.AgentName = b.Spec.Name
	} else if s.AgentName == "" {
		s.AgentName = s.Agent
	}
	if m := modelapp.FindModel(models, string(cfg.Model)); m != nil {
		s.Model = m.Key
	}
	if cfg.ImageParams != nil {
		s.ImageParams = runevent.ImageParamsOf(*cfg.ImageParams)
	}
	return s
}

// signer signs owner's stored images for the stream; nil without files.
func (d *deps) signer(owner kernel.OwnerID) stream.ImageSigner {
	if d.images == nil {
		return nil
	}
	return func(ctx context.Context, key string) (string, error) {
		s, err := d.images.Sign(ctx, owner, key)
		if err != nil && ctx.Err() == nil {
			d.log.WarnContext(ctx, "compat/chat: blob not signed; its image is left out", "key", key, "err", err)
		}
		return s.URL, err
	}
}

// subagents are the sub-agents run exec delegated to and its foreground
// transfers, as the caller sees them.
func (d *deps) subagents(p kernel.Principal, exec kernel.ExecID) *stream.Subagents {
	return &stream.Subagents{Children: stream.ChildrenOf(d.exec, p),
		Delegations: func(ctx context.Context) iter.Seq2[[]execapp.Delegation, error] {
			return d.exec.ForegroundCalls(ctx, p, exec, stream.TransferTools)
		}, Log: d.log}
}

// follow is the run stream of exec as the caller sees it.
func (d *deps) follow(p kernel.Principal, exec kernel.ExecID) stream.Follow {
	return func(ctx context.Context, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
		return d.exec.Follow(ctx, p, exec, cur)
	}
}
