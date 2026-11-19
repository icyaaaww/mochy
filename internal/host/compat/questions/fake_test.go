package questions

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// world is the fake question use cases: one question per (branch, call)
// with how it concluded, the calls the routes made, and the error the next
// use case returns.
type world struct {
	questions map[string]inboxdomain.Question
	outcomes  map[inboxdomain.QuestionID]inboxdomain.Outcome
	owners    map[kernel.BranchID]kernel.OwnerID
	calls     []string
	err       error
}

func (w *world) ByCall(_ context.Context, p kernel.Principal, b kernel.BranchID, wire string) (inboxapp.Asked, error) {
	q, ok := w.questions[string(b)+"/"+wire]
	if !ok || q.Owner() != p.Owner {
		return inboxapp.Asked{}, fmt.Errorf("%w: question", inboxapp.ErrNotFound)
	}
	return inboxapp.Asked{Question: q, Outcome: w.outcomes[q.ID()]}, nil
}

func (w *world) BranchOwner(_ context.Context, b kernel.BranchID) (kernel.OwnerID, error) {
	o, ok := w.owners[b]
	if !ok {
		return "", kit.ErrNoBranch
	}
	return o, nil
}

func (w *world) Answer(_ context.Context, p kernel.Principal, id inboxdomain.QuestionID, ans inboxdomain.Answer) (inboxdomain.Outcome, error) {
	if ans.Verdict != nil {
		w.calls = append(w.calls, fmt.Sprintf("answer %s %s verdict %+v", p.Owner, id, *ans.Verdict))
		return inboxdomain.Answered(ans), w.err
	}
	w.calls = append(w.calls, fmt.Sprintf("answer %s %s %+v", p.Owner, id, ans.Selections))
	return inboxdomain.Answered(ans), w.err
}

func (w *world) ReportPresence(_ context.Context, p kernel.Principal, id inboxdomain.QuestionID, rep inboxdomain.ClientReport) error {
	w.calls = append(w.calls, fmt.Sprintf("presence %s %s %+v", p.Owner, id, rep))
	return w.err
}

func (w *world) PendingOnBranch(_ context.Context, p kernel.Principal, b kernel.BranchID) ([]inboxapp.Watched, error) {
	var out []inboxapp.Watched
	for _, q := range w.questions {
		if q.Branch() == b && q.Owner() == p.Owner && w.outcomes[q.ID()].Pending() {
			out = append(out, inboxapp.Watched{Question: q, Presence: inboxdomain.NewPresence(q.PresenceKey())})
		}
	}
	return out, w.err
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

// asked is alice's pending question on b1 under the model's call id wire.
func asked(wire string, kind inboxdomain.QuestionKind) inboxdomain.Question {
	in := inboxdomain.AskIntent{Kind: kind, Prompts: []inboxdomain.Prompt{
		{Text: "Which DB?", Options: []inboxdomain.Option{{Label: "Postgres"}, {Label: "MySQL"}}},
		{Text: "Which features?", Options: []inboxdomain.Option{{Label: "Auth"}, {Label: "Billing"}}, MultiSelect: true}}}
	if kind == inboxdomain.KindApproval {
		in = inboxdomain.AskIntent{Kind: kind, Subject: &inboxdomain.ApprovalSubject{Kind: inboxdomain.MountMachine, Target: "m1"}}
	}
	s := inboxdomain.AskSpec{Owner: "alice", Branch: "b1", RootBranch: "b1", Run: "r1", RootRun: "r1", ToolCallID: wire + "#0",
		WireCall: wire, Policy: inboxdomain.AwayPolicy{AwayTimeout: 30 * time.Second}, Intent: in}
	q, _, err := inboxdomain.Ask(inboxdomain.QuestionIDFor(s.Run, s.ToolCallID), s, inboxdomain.NewPresence(q0key), t0)
	if err != nil {
		panic(err)
	}
	return q
}

var q0key = inboxdomain.PresenceKey{Owner: "alice", RootRun: "r1"}

func newWorld() *world {
	return &world{questions: map[string]inboxdomain.Question{"b1/call_1": asked("call_1", inboxdomain.KindQuestion)},
		outcomes: map[inboxdomain.QuestionID]inboxdomain.Outcome{},
		owners:   map[kernel.BranchID]kernel.OwnerID{"b1": "alice", "b2": "bob"}}
}

// serve runs one request as who ("" is anonymous) through the routes.
func serve(w *world, d *deps, who, method, path, body string) *httptest.ResponseRecorder {
	if d == nil {
		d = &deps{q: w, owners: w,
			clock: fixedClock{t0.Add(10 * time.Second)}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	mux := http.NewServeMux()
	d.register(mux)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if who != "" {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: kernel.OwnerID(who)}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}
