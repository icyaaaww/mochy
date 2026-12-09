package chat

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/host/compat/stream"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

var errNoRun = errors.New("run not found")

// cursor is the old resume position: from=round wins, then ?offset (a
// non-numeric or negative one is a 400), then Last-Event-ID (an invalid
// one is 0).
func cursor(r *http.Request) (n int64, round bool, ok bool) {
	q := r.URL.Query()
	if q.Get("from") == "round" {
		return 0, true, true
	}
	if s := q.Get("offset"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		return n, false, err == nil && n >= 0
	}
	if n, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && n >= 0 {
		return n, false, true
	}
	return 0, false, true
}

// runOf is the branch's active run, else its last one, when the caller
// owns it and it is not hidden.
func (d *deps) runOf(ctx context.Context, p kernel.Principal, b kernel.BranchID) (*rundomain.Record, error) {
	run, err := d.runs.Active(ctx, b)
	if err == nil && run == nil {
		run, err = d.runs.Last(ctx, b)
	}
	if err != nil {
		return nil, err
	}
	if run == nil || run.Owner != p.Owner || runapp.RecordProps(ctx, d.log, *run).Hidden {
		return nil, errNoRun
	}
	return run, nil
}

// events resumes the branch's run at the client's cursor.
func (d *deps) events(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	n, round, ok := cursor(r)
	if !ok {
		errorBody(w, http.StatusBadRequest, "invalid offset")
		return
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		errorBody(w, http.StatusNotFound, errNoRun.Error())
		return
	}
	run, err := d.runOf(r.Context(), p, b)
	var h execdomain.StreamHead
	if err == nil {
		h, err = d.streams.Head(r.Context(), p, run.Exec())
	}
	switch {
	case errors.Is(err, errNoRun), errors.Is(err, execapp.ErrNotFound):
		errorBody(w, http.StatusNotFound, errNoRun.Error())
		return
	case err != nil:
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	plan := stream.Resume(h, n)
	if round {
		plan = stream.ResumeRound(h)
	}
	if plan.Done {
		errorBody(w, http.StatusNotFound, errNoRun.Error())
		return
	}
	s := d.started(r.Context(), d.catalog(r.Context(), p.Owner), *run, string(run.AdmitKey))
	s.Subagents = d.subagents(p, run.Exec())
	stream.Serve(w, r, s, plan, d.follow(p, run.Exec()))
}

var errNoRunID = errors.New("run ID is required")

// cancelSession stops the branch's active run through its root execution.
// Like the old fallback to the latest stream, a branch whose last run has
// ended answers cancelled with nothing to stop; one that never had a run
// is 404.
func (d *deps) cancelSession(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, err := kit.Session(r.PathValue("id"))
	var run *rundomain.Record
	if err == nil {
		run, err = d.runOf(r.Context(), p, b)
	}
	switch {
	case errors.Is(err, kernel.ErrInvalidID), errors.Is(err, errNoRun):
		errorBody(w, http.StatusNotFound, errNoRun.Error())
		return
	case err != nil:
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	case run.Ended():
		kit.JSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
		return
	}
	_, err = d.exec.Cancel(r.Context(), execapp.CancelCmd{Owner: p.Owner, ID: run.Exec(), Reason: execdomain.UserStop})
	switch {
	case errors.Is(err, execapp.ErrNotFound):
		errorBody(w, http.StatusNotFound, errNoRun.Error())
	case err != nil:
		kit.Error(w, d.log, kit.CodeInternal, err)
	default:
		kit.JSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
	}
}

// cancelRun stops what the client admitted under its runId, before or
// after the stream started: the run, or the turn it queued.
func (d *deps) cancelRun(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	key, err := kit.AdmitKey(r.PathValue("id"))
	if err != nil {
		errorBody(w, http.StatusBadRequest, err.Error())
		return
	}
	if key == "" {
		errorBody(w, http.StatusBadRequest, errNoRunID.Error())
		return
	}
	switch err := d.stop.Do(r.Context(), p, key); {
	case err == nil:
		kit.JSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
	case errors.Is(err, rundomain.ErrReceiptDelivered):
		kit.Error(w, d.log, kit.CodeInboxNotPending, err)
	case errors.Is(err, execapp.ErrNotFound), errors.Is(err, rundomain.ErrRunNotFound):
		errorBody(w, http.StatusNotFound, errNoRun.Error())
	default:
		kit.Error(w, d.log, kit.CodeInternal, err)
	}
}

// activeRun is one entry of the old GET /v1/sessions/active; runId is the
// admit key, the client's id of the run.
type activeRun struct {
	ThreadID  string    `json:"threadId"`
	SessionID string    `json:"sessionId"`
	RunID     string    `json:"runId"`
	AgentID   string    `json:"agentId,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	AgentName string    `json:"agentName,omitempty"`
	UserID    string    `json:"userId"`
	StartedAt time.Time `json:"startedAt"`
}

// active lists the caller's running root runs by start time; a
// delegated run streams inside its parent's, and hidden runs are excluded.
func (d *deps) active(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	views, err := d.queries.ListActiveRuns(r.Context(), p, nil)
	if err != nil {
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	models := d.catalog(r.Context(), p.Owner)
	out := make([]activeRun, 0, len(views))
	for _, rv := range views {
		if rv.Lineage.Parent != nil {
			continue
		}
		rec := rundomain.Record{ID: rv.ID, Owner: p.Owner, Tree: rv.Tree, Branch: rv.Branch, Kind: rv.Kind,
			Config: rv.Config, Lineage: rv.Lineage, AdmittedAt: rv.StartedAt, AdmitKey: rv.AdmitKey}
		s := d.started(r.Context(), models, rec, string(rv.AdmitKey))
		out = append(out, activeRun{ThreadID: s.Thread, SessionID: s.Session, RunID: s.Run, AgentID: s.Agent,
			Mode: s.Mode, AgentName: s.AgentName, StartedAt: s.StartedAt})
	}
	slices.SortStableFunc(out, func(a, b activeRun) int { return cmp.Compare(a.StartedAt.UnixNano(), b.StartedAt.UnixNano()) })
	kit.JSON(w, http.StatusOK, map[string]any{"runs": out})
}
