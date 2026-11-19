package data_test

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func testEarlyStops(t *testing.T, e *env) {
	id := newID("early")
	record := func(owner kernel.OwnerID, id kernel.ExecID) (bool, error) {
		var started bool
		err := do(t, e, func(u app.Unit) error {
			var err error
			started, err = u.EarlyStops().Record(bg, owner, id, domain.UserStop)
			return err
		})
		return started, err
	}
	claim := func(owner kernel.OwnerID, id kernel.ExecID, wantFresh bool) *domain.EarlyStop {
		var s *domain.EarlyStop
		var fresh bool
		must(t, "claim", do(t, e, func(u app.Unit) error {
			var err error
			s, fresh, err = u.EarlyStops().ClaimStart(bg, owner, id)
			return err
		}))
		if fresh != wantFresh {
			t.Fatalf("claim of %s/%s fresh = %v, want %v", owner, id, fresh, wantFresh)
		}
		return s
	}
	for range 2 {
		if started, err := record("o1", id); started || err != nil {
			t.Fatalf("record before start = %v, %v", started, err)
		}
	}
	if s := claim("o2", id, true); s != nil {
		t.Fatalf("another owner's claim saw %+v", s)
	}
	if s := claim("o1", id, false); s == nil || s.Reason != domain.UserStop || s.Owner != "o1" {
		t.Fatalf("claim: %+v", s)
	}
	// o2's claim holds id with no execution: an admission that only
	// queued. A stop there finds nothing to stop.
	if _, err := record("o2", id); !errors.Is(err, app.ErrStartClaimed) {
		t.Fatalf("record after a claim without a start = %v, want ErrStartClaimed", err)
	}
	if s := claim("o2", id, false); s != nil {
		t.Fatalf("a repeated claim saw %+v", s)
	}

	// Through the service: a stop that came first makes Start cancelling.
	early := newID("early")
	res, err := e.svc.Cancel(bg, app.CancelCmd{Owner: "o1", ID: early, Reason: domain.UserStop})
	must(t, "early cancel", err)
	if !res.Early {
		t.Fatalf("cancel of an absent id: %+v", res)
	}
	x, _, err := e.svc.Start(bg, app.StartCmd{ID: early, Kind: domain.KindRun, Delivery: domain.Foreground,
		Work: workdomain.ItemID(newID("w")), Owner: "o1", Branch: "b", RootRun: "r"})
	must(t, "start after stop", err)
	if x.State() != domain.StateStopping {
		t.Fatalf("started %s, want stopping", x.State())
	}
	if started, err := record("o1", early); !started || err != nil {
		t.Fatalf("record after the start = %v, %v; want started", started, err)
	}
	e.work.mu.Lock()
	defer e.work.mu.Unlock()
	if len(e.work.cancelled) != 1 || e.work.cancelled[0] != x.Work() {
		t.Fatalf("work cancelled: %v", e.work.cancelled)
	}
}

func testDescendants(t *testing.T, e *env) {
	root, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	rx, _ := get(t, e, root)
	child := func(parent kernel.ExecID) kernel.ExecID {
		id := newID("c")
		_, _, err := e.svc.Start(bg, app.StartCmd{ID: id, Kind: domain.KindTool, Parent: parent, Delivery: domain.Foreground,
			Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun})
		must(t, "start child", err)
		return id
	}
	c1 := child(root)
	g1 := child(c1)
	c2 := child(root)
	var desc []domain.EdgeRow
	var kids []*domain.Execution
	must(t, "descendants", do(t, e, func(u app.Unit) error {
		var err error
		if desc, err = u.Executions().Descendants(bg, root); err != nil {
			return err
		}
		kids, err = u.Executions().Children(bg, root)
		return err
	}))
	got := map[kernel.ExecID]kernel.ExecID{}
	for _, r := range desc {
		got[r.Child] = r.Parent
		if r.Root != root || r.HasWork || r.Delivery != domain.Foreground {
			t.Errorf("edge %+v", r)
		}
	}
	want := map[kernel.ExecID]kernel.ExecID{c1: root, g1: c1, c2: root}
	if len(got) != len(want) || got[c1] != root || got[g1] != c1 || got[c2] != root {
		t.Fatalf("descendants %v, want %v", got, want)
	}
	if len(kids) != 2 {
		t.Fatalf("children: %d", len(kids))
	}
	rows, err := e.svc.Lineage(bg, kernel.Principal{Owner: "o1"}, root)
	must(t, "lineage", err)
	if len(rows) != 4 || rows[0].Child != root {
		t.Fatalf("lineage: %+v", rows)
	}
}
