package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
)

// messageJSON is the only message shape a client may post: user text and
// user input parts. Role, tool calls and extras are the server's.
type messageJSON struct {
	Content string          `json:"content"`
	Parts   json.RawMessage `json:"user_input_multi_content,omitempty"`
}

type postJSON struct {
	Key     string              `json:"key"`
	Message *messageJSON        `json:"message"`
	Agent   *app.AgentSelection `json:"agent,omitempty"`
}

// forkJSON names the fork point by exactly one of From (node id), FromNo
// (message number) and FromRoot.
type forkJSON struct {
	postJSON
	From     kernel.NodeID `json:"from,omitempty"`
	FromNo   int64         `json:"from_no,omitempty"`
	FromRoot bool          `json:"from_root,omitempty"`
}

// regenerateJSON: AtNo is the user node to rerun from, 0 for the branch's
// last visible one; Tree, when given, must be the branch's.
type regenerateJSON struct {
	Key   string              `json:"key"`
	Tree  kernel.TreeID       `json:"tree,omitempty"`
	AtNo  int64               `json:"at_no,omitempty"`
	Agent *app.AgentSelection `json:"agent,omitempty"`
}

type keyJSON struct {
	Key string `json:"key"`
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	h.post(w, r, func(p kernel.Principal, in app.SendInput) (app.AdmitOutput, error) {
		return h.admission.Send(r.Context(), p, in)
	})
}

func (h *Handler) sendNowRoute(w http.ResponseWriter, r *http.Request) {
	h.post(w, r, func(p kernel.Principal, in app.SendInput) (app.AdmitOutput, error) {
		return h.sendNow.Do(r.Context(), p, in)
	})
}

// post serves the two message routes of an existing branch.
func (h *Handler) post(w http.ResponseWriter, r *http.Request, do func(kernel.Principal, app.SendInput) (app.AdmitOutput, error)) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body postJSON
	in, err := sendInput(r, &body)
	if err == nil {
		in.Branch, err = pathID[kernel.BranchID](r)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	respond(w, r)(do(p, in))
}

func (h *Handler) continueRun(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body keyJSON
	err := decode(r, &body)
	b, berr := pathID[kernel.BranchID](r)
	key, kerr := admitKey(body.Key)
	if err = firstErr(err, berr, kerr); err != nil {
		writeError(w, r, err)
		return
	}
	respond(w, r)(h.admission.ContinueRun(r.Context(), p, b, key))
}

func (h *Handler) newTree(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body postJSON
	in, err := sendInput(r, &body)
	if err != nil {
		writeError(w, r, err)
		return
	}
	respond(w, r)(h.admission.AdmitRun(r.Context(), p, app.AdmitRunInput{Target: domain.NewTree(),
		Key: in.Key, Message: in.Message, Agent: in.Agent}))
}

func (h *Handler) fork(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body forkJSON
	in, err := sendInput(r, &body)
	t, terr := pathID[kernel.TreeID](r)
	target, ferr := forkTarget(t, body)
	if err = firstErr(err, terr, ferr); err != nil {
		writeError(w, r, err)
		return
	}
	respond(w, r)(h.admission.AdmitRun(r.Context(), p, app.AdmitRunInput{Target: target,
		Key: in.Key, Message: in.Message, Agent: in.Agent}))
}

func forkTarget(t kernel.TreeID, b forkJSON) (domain.AdmitTarget, error) {
	n := 0
	for _, set := range []bool{b.From != "", b.FromNo != 0, b.FromRoot} {
		if set {
			n++
		}
	}
	switch {
	case n != 1 || b.FromNo < 0:
		return domain.AdmitTarget{}, fmt.Errorf("%w: give one of from, from_no, from_root", errBadRequest)
	case b.FromNo > 0:
		return domain.ForkAtNo(t, b.FromNo), nil
	case b.FromRoot:
		return domain.ForkFromRoot(t), nil
	}
	from, err := kernel.ParseID[kernel.NodeID](string(b.From))
	return domain.Fork(t, from), err
}

func (h *Handler) regenerate(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body regenerateJSON
	err := decode(r, &body)
	b, berr := pathID[kernel.BranchID](r)
	key, kerr := admitKey(body.Key)
	if err = firstErr(err, berr, kerr); err == nil && body.AtNo < 0 {
		err = fmt.Errorf("%w: at_no", errBadRequest)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	respond(w, r)(h.admission.Regenerate(r.Context(), p, app.RegenerateInput{Branch: b, Tree: body.Tree,
		AtNo: body.AtNo, Key: key, Agent: body.Agent}))
}

func (b *postJSON) post() *postJSON { return b }

// sendInput decodes body and converts its message into the app's message
// type, a user message with only the whitelisted content.
func sendInput(r *http.Request, body interface{ post() *postJSON }) (app.SendInput, error) {
	if err := decode(r, body); err != nil {
		return app.SendInput{}, err
	}
	b := body.post()
	key, err := admitKey(b.Key)
	if err != nil {
		return app.SendInput{}, err
	}
	if b.Message == nil {
		return app.SendInput{}, fmt.Errorf("%w: message is required", errBadRequest)
	}
	raw, err := json.Marshal(struct {
		Role string `json:"role"`
		messageJSON
	}{"user", *b.Message})
	if err != nil {
		return app.SendInput{}, err
	}
	in := app.SendInput{Key: key, Agent: b.Agent}
	if err := json.Unmarshal(raw, &in.Message); err != nil {
		return app.SendInput{}, fmt.Errorf("%w: message: %v", errBadRequest, err)
	}
	return in, nil
}

// admitKey requires a request identifier, then applies the shared client key rule.
func admitKey(s string) (domain.AdmitKey, error) {
	if s == "" {
		return "", fmt.Errorf("%w: key is required", errBadRequest)
	}
	k, err := domain.ParseAdmitKey(s)
	if err != nil {
		return "", fmt.Errorf("%w: key: %w", errBadRequest, err)
	}
	return k, nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

type admitJSON struct {
	Run      kernel.RunID    `json:"run,omitempty"`
	Exec     kernel.ExecID   `json:"exec,omitempty"`
	Tree     kernel.TreeID   `json:"tree"`
	Branch   kernel.BranchID `json:"branch"`
	Item     string          `json:"item,omitempty"`
	Queued   bool            `json:"queued"`
	Replayed bool            `json:"replayed"`
}

// respond writes an admission: 202, since the run proceeds in the
// background and the client follows it through Exec; a replay is 202 too,
// with replayed set. A queued message names its receipt as item.
func respond(w http.ResponseWriter, r *http.Request) func(app.AdmitOutput, error) {
	return func(out app.AdmitOutput, err error) {
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusAccepted, admitJSON{Run: out.Run, Exec: out.Exec, Tree: out.Tree,
			Branch: out.Branch, Item: out.Item, Queued: out.Queued, Replayed: out.Replayed})
	}
}

// stopByKey stops what the caller admitted under its key: 204 once the
// stop is recorded, 409 when the queued receipt was already delivered.
func (h *Handler) stopByKey(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body keyJSON
	err := decode(r, &body)
	key, kerr := admitKey(body.Key)
	if err = firstErr(err, kerr); err == nil {
		err = h.stop.Do(r.Context(), p, key)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
