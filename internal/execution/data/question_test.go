package data_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// testServiceQuestion: a question is a foreground child without a stream
// or a lease. EndTree ends it once by its CAS and routes it to
// its live parent; a second end is a no-op. A question still live when
// its parent ends is interrupted in that Tx and goes nowhere. Every other
// shape of question is refused.
func testServiceQuestion(t *testing.T, e *env) {
	root, rl := startRun(t, e)
	rx, _ := get(t, e, root)
	start := func(c app.StartCmd) (kernel.ExecID, *kernel.LeaseRef, error) {
		c.Kind, c.Owner, c.Branch, c.RootRun = domain.KindQuestion, "o1", rx.Placement().Branch, rx.Placement().RootRun
		if c.ID == "" {
			c.ID = newID("q")
		}
		_, l, err := e.svc.Start(bg, c)
		return c.ID, l, err
	}
	for name, c := range map[string]app.StartCmd{
		"a root question":       {Delivery: domain.Foreground},
		"a background question": {Parent: root, Delivery: domain.Background, Work: workdomain.ItemID(newID("w"))},
		"a question with work":  {Parent: root, Delivery: domain.Foreground, Work: workdomain.ItemID(newID("w"))},
	} {
		if _, _, err := start(c); err == nil {
			t.Fatalf("%s started", name)
		}
	}
	answered, lease, err := start(app.StartCmd{Parent: root, Delivery: domain.Foreground})
	must(t, "start", err)
	if lease != nil {
		t.Fatalf("a question got lease %+v", *lease)
	}
	open, _, err := start(app.StartCmd{Parent: root, Delivery: domain.Foreground})
	must(t, "start another", err)
	result := domain.ResultRef{Inline: []byte(`{"kind":"answered"}`)}
	end := func(id kernel.ExecID) error {
		return do(t, e, func(u app.Unit) error {
			return e.svc.EndTree(bg, u, id, kernel.LeaseRef{}, domain.Outcome{Status: domain.Completed}, result)
		})
	}
	must(t, "answer", end(answered))
	x, v := get(t, e, answered)
	if !x.IsEnded() || x.State() != domain.StateEnded || string(x.Result().Inline) != string(result.Inline) {
		t.Fatalf("answered question %s %+v", x.State(), x.Result())
	}
	must(t, "answer again", end(answered))
	if _, again := get(t, e, answered); again != v {
		t.Fatalf("a second end wrote: version %d, then %d", v, again)
	}
	must(t, "deliver", do(t, e, func(u app.Unit) error { return e.svc.ClaimDeliveryIn(bg, u, answered, domain.ToParent) }))
	wantErr(t, "deliver twice", do(t, e, func(u app.Unit) error {
		return e.svc.ClaimDeliveryIn(bg, u, answered, domain.ToParent)
	}), domain.ErrAlreadyDelivered)

	a, err := e.svc.OpenAttempt(bg, root, rl, 1, false, nil)
	must(t, "open root", err)
	must(t, "end root", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}))
	x, _ = get(t, e, open)
	if x.State() != domain.StateDelivered || x.Outcome().Status != domain.Interrupted || x.Route() != domain.ToNone {
		t.Fatalf("question open at the root's end: %s %+v %s", x.State(), x.Outcome(), x.Route())
	}
}
