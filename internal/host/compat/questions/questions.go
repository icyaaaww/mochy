// Package questions is the old AskUserQuestion contract over inbox's native
// question use cases: POST /v1/sessions/{id}/questions/{call}/answer, POST
// .../presence and GET /v1/sessions/{id}/questions. A question is
// addressed by the session's branch and the model's call id, so a
// sub-agent's question is found from its root branch.
package questions

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// The use cases the routes call, declared here with only the methods used.
type (
	questionUses interface {
		ByCall(ctx context.Context, p kernel.Principal, b kernel.BranchID, wire string) (inboxapp.Asked, error)
		Answer(ctx context.Context, p kernel.Principal, id inboxdomain.QuestionID, a inboxdomain.Answer) (inboxdomain.Outcome, error)
		ReportPresence(ctx context.Context, p kernel.Principal, id inboxdomain.QuestionID, r inboxdomain.ClientReport) error
		PendingOnBranch(ctx context.Context, p kernel.Principal, b kernel.BranchID) ([]inboxapp.Watched, error)
	}
	clock interface{ Now() time.Time }
)

type deps struct {
	q      questionUses
	owners kit.BranchOwners
	clock  clock
	log    *slog.Logger
}

// Register mounts the old question routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{owners: kit.Owners{Branches: s.Branches}, log: s.Log()}
	if s.Clock != nil {
		d.clock = s.Clock
	}
	// Unwired use cases stay a nil interface, so the routes answer 503.
	if s.Questions != nil {
		d.q = s.Questions
	}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{id}/questions/{call}/answer", d.answerQuestion)
	mux.HandleFunc("POST /v1/sessions/{id}/questions/{call}/presence", d.reportPresence)
	mux.HandleFunc("GET /v1/sessions/{id}/questions", d.pending)
}

// maxBody bounds an answer or presence body.
const maxBody = 64 << 10

// The old codes of the question routes.
const (
	codeInvalidAnswer   = "INVALID_ANSWER"
	codeInvalidPresence = "INVALID_PRESENCE"
)

var (
	errForbidden   = errors.New("forbidden")
	errUnavailable = errors.New("questions unavailable")
	errBadBody     = errors.New("invalid request body")
	// errNoSession is the one text of a missing branch and of someone
	// else's, so the reply does not say which (code:inbox#21).
	errNoSession = errors.New("session not found")
	errSettled   = errors.New("question is no longer pending")
)

type answerBody struct {
	Answers []struct {
		Selected []string `json:"selected"`
		Other    string   `json:"other,omitempty"`
	} `json:"answers"`
}

// answer is the body as an answer to q. An approval's card is answered by
// picking one of its two options, which is the verdict; anything else is
// left for the answer's validation to refuse.
func (b answerBody) answer(q inboxdomain.Question) inboxdomain.Answer {
	if c := q.Intent().Approval; c != nil && len(b.Answers) == 1 && len(b.Answers[0].Selected) == 1 && b.Answers[0].Other == "" {
		if v, ok := c.Verdict(b.Answers[0].Selected[0]); ok {
			return inboxdomain.Answer{Verdict: &v}
		}
	}
	a := inboxdomain.Answer{Selections: make([]inboxdomain.Selection, len(b.Answers))}
	for i, x := range b.Answers {
		a.Selections[i] = inboxdomain.Selection{Labels: x.Selected, Other: x.Other}
	}
	return a
}

type presenceBody struct {
	Client   string `json:"client"`
	Watching bool   `json:"watching"`
	Engaged  bool   `json:"engaged,omitempty"`
	Seq      int64  `json:"seq,omitempty"`
}

func (d *deps) now() time.Time {
	if d.clock == nil {
		return time.Now()
	}
	return d.clock.Now()
}
