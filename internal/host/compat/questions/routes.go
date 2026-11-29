package questions

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// answerQuestion is POST .../answer: 200 {status: answered}.
func (d *deps) answerQuestion(w http.ResponseWriter, r *http.Request) {
	var body answerBody
	p, q, ok := d.question(w, r, &body, codeInvalidAnswer)
	if !ok {
		return
	}
	if _, err := d.q.Answer(r.Context(), p, q.ID(), body.answer(q)); err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"status": runevent.QuestionAnswered})
}

// reportPresence is POST .../presence: 204.
func (d *deps) reportPresence(w http.ResponseWriter, r *http.Request) {
	var b presenceBody
	p, q, ok := d.question(w, r, &b, codeInvalidPresence)
	if !ok {
		return
	}
	rep := inboxdomain.ClientReport{Client: b.Client, Watching: b.Watching, Engaged: b.Engaged, Seq: b.Seq}
	if err := d.q.ReportPresence(r.Context(), p, q.ID(), rep); err != nil {
		d.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pending is GET /v1/sessions/{id}/questions: {questions: [...]}, each in
// the ask_user_question event shape, [] when there is none. An approval with
// a card is listed with it, as the old mount prompt was.
func (d *deps) pending(w http.ResponseWriter, r *http.Request) {
	if !d.serving(w, d.q != nil) {
		return
	}
	p, b, ok := d.session(w, r)
	if !ok {
		return
	}
	ws, err := d.q.PendingOnBranch(r.Context(), p, b)
	if err != nil {
		d.fail(w, err)
		return
	}
	now := d.now()
	out := make([]runevent.AskUserQuestion, 0, len(ws))
	for _, x := range ws {
		if x.Question.Kind() != inboxdomain.KindQuestion && x.Question.Intent().Approval == nil {
			continue
		}
		out = append(out, inboxapp.QuestionStatusEvent(x.Question, x.Question.WireCall(), x.Presence, now))
	}
	kit.JSON(w, http.StatusOK, map[string]any{"questions": out})
}

// question decodes the body and resolves the session's question named by
// the path's call; ok is false once a reply is written. A settled question
// is 409 here, so a repeated answer is refused as the old route did.
func (d *deps) question(w http.ResponseWriter, r *http.Request, body any, badCode string) (kernel.Principal, inboxdomain.Question, bool) {
	if !d.serving(w, d.q != nil) {
		return kernel.Principal{}, inboxdomain.Question{}, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(body); err != nil {
		kit.Error(w, d.log, badCode, errBadBody)
		return kernel.Principal{}, inboxdomain.Question{}, false
	}
	p, b, ok := d.session(w, r)
	if !ok {
		return p, inboxdomain.Question{}, false
	}
	a, err := d.q.ByCall(r.Context(), p, b, r.PathValue("call"))
	switch {
	case err != nil:
		d.fail(w, err)
		return p, a.Question, false
	case !a.Pending():
		kit.Error(w, d.log, kit.CodeQuestionNotPending, errSettled)
		return p, a.Question, false
	}
	return p, a.Question, true
}

// serving answers 503 while the use case is not wired. Like old
// internal/api/ask_user.go:84-150 it does not look at readiness: an answer
// while the process boots or drains is a stored write the next process
// reads.
func (d *deps) serving(w http.ResponseWriter, wired bool) bool {
	if !wired {
		kit.Error(w, d.log, kit.CodeServiceUnavailable, errUnavailable)
		return false
	}
	return true
}

// session authenticates the request and resolves its branch: 403 for an
// anonymous request, and one 404 for a missing branch and someone else's.
func (d *deps) session(w http.ResponseWriter, r *http.Request) (kernel.Principal, kernel.BranchID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.Error(w, d.log, kit.CodeForbidden, errForbidden)
		return p, "", false
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		kit.Error(w, d.log, kit.CodeNotFound, errNoSession)
		return p, "", false
	}
	owner, err := d.owners.BranchOwner(r.Context(), b)
	switch {
	case errors.Is(err, kit.ErrNoBranch) || (err == nil && owner != p.Owner):
		kit.Error(w, d.log, kit.CodeNotFound, errNoSession)
		return p, "", false
	case err != nil:
		d.fail(w, err)
		return p, "", false
	}
	return p, b, true
}

func (d *deps) fail(w http.ResponseWriter, err error) {
	switch {
	// A call with no question on one's own branch is not pending, as the
	// old store's missing row was; the branch check above already hid
	// someone else's.
	case errors.Is(err, inboxapp.ErrNotFound), errors.Is(err, inboxapp.ErrAlreadySettled):
		kit.Error(w, d.log, kit.CodeQuestionNotPending, errSettled)
	case errors.Is(err, inboxdomain.ErrInvalidAnswer):
		kit.Error(w, d.log, codeInvalidAnswer, err)
	case errors.Is(err, inboxdomain.ErrInvalidPresence):
		kit.Error(w, d.log, codeInvalidPresence, err)
	default:
		kit.Error(w, d.log, kit.CodeInternal, err)
	}
}
