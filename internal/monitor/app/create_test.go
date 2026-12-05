package app_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestCreateAdmitsAndSchedulesTheFirstTick(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		before := f.version(tree)
		m := f.create(f.in("c1", every(everyTenMin, "")))
		want := start.Add(10 * time.Minute)
		switch {
		case m.ID != domain.NewID("c1") || m.Owner != owner || m.Branch != branch || m.Tree != tree:
			t.Fatalf("identity %+v", m)
		case m.RootBranch != branch || m.RootTree != tree:
			t.Fatalf("a plain branch is its own conversation: %s %s", m.RootBranch, m.RootTree)
		case !m.NextAt.Equal(want) || !m.ExpiresAt.Equal(start.Add(domain.DefaultExpiry)) || !m.Active():
			t.Fatalf("schedule %+v", m)
		case m.World != (execenv.Ref{}) || f.targets.opens != 0:
			t.Fatalf("a monitor without a command touched a world: %+v", m.World)
		}
		if got := f.row(m.ID); got.CreateExec != "c1" || !got.NextAt.Equal(want) {
			t.Fatalf("stored %+v", got)
		}
		it := f.item(m.ID)
		if it.State() != workdomain.Scheduled || !it.Due().Equal(want) || string(it.Payload()) != string(m.ID) {
			t.Fatalf("item %v due %v payload %q", it.State(), it.Due(), it.Payload())
		}
		if f.version(tree) == before {
			t.Fatal("create did not move the conversation's list version")
		}
		if _, ok := f.claim(); ok {
			t.Fatal("the first tick ran before its time")
		}
	})
}

func TestCreatePinsTheCommandsWorld(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		if m.World != f.world.ref || m.Machine != "" || m.WorldKey != "" || m.Command != "check" {
			t.Fatalf("pinned %+v %s %s %q", m.World, m.Machine, m.WorldKey, m.Command)
		}
		if got := f.row(m.ID); got.World != f.world.ref {
			t.Fatalf("stored world %+v", got.World)
		}
	})
}

func TestCreateReplayReturnsTheOriginal(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		first := f.create(f.in("c0", every(everyTenMin, "")))
		f.to(start.Add(time.Minute))
		again := f.create(f.in("c0", once(start.Add(time.Hour), "other")))
		if again.ID != first.ID || !again.NextAt.Equal(first.NextAt) || again.Command != "" {
			t.Fatalf("replay %+v, want the original %+v", again, first)
		}
		for i := 1; i < domain.MaxActivePerConversation; i++ {
			f.create(f.in(fmt.Sprintf("c%d", i), every(everyTenMin, "")))
		}
		full := f.create(f.in("c0", every(everyTenMin, "")))
		if full.ID != first.ID {
			t.Fatalf("a replay at the limit got %s", full.ID)
		}
		if _, err := f.svc.Create(f.ctx(), f.in("c20", every(everyTenMin, ""))); !errors.Is(err, domain.ErrRejected) {
			t.Fatalf("the 21st active monitor: %v", err)
		}
		if _, err := f.svc.Stop(f.ctx(), domain.Reach{Owner: owner, Tree: tree}, first.ID); err != nil {
			t.Fatal(err)
		}
		f.create(f.in("c20", every(everyTenMin, "")))
	})
}

func TestCreateCountsTheUsersConversation(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.subAgent("t2", "b2")
		f.openRoot("t3", "b3")
		before := f.version(tree)
		in := f.in("s0", every(everyTenMin, ""))
		in.Branch, in.Tree = "b2", "t2"
		m, err := f.svc.Create(f.ctx(), in)
		if err != nil {
			t.Fatal(err)
		}
		if m.Branch != "b2" || m.Tree != "t2" || m.RootBranch != branch || m.RootTree != tree {
			t.Fatalf("sub-agent monitor %+v", m)
		}
		if f.version(tree) == before {
			t.Fatal("a sub-agent's monitor did not refresh the user's conversation")
		}
		for i := 1; i < domain.MaxActivePerConversation; i++ {
			f.create(f.in(fmt.Sprintf("c%d", i), every(everyTenMin, "")))
		}
		in.Exec = "s1"
		if _, err := f.svc.Create(f.ctx(), in); !errors.Is(err, domain.ErrRejected) {
			t.Fatalf("a sub-agent over its conversation's limit: %v", err)
		}
		other := f.in("o1", every(everyTenMin, ""))
		other.Branch, other.Tree = "b3", "t3"
		f.create(other)
	})
}

func TestCreateRefusalsWriteNothing(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		short := f.in("short", every(everyMinute, ""))
		noWorld := f.in("noworld", every(everyMinute, "check"))
		noWorld.World = nil
		nowhere := f.in("nowhere", every(everyMinute, "check"))
		nowhere.World = &memWorld{}
		boom := errors.New("lineage unreadable")
		cases := []struct {
			name string
			in   app.CreateInput
			fail func()
			want error
		}{
			{"admission", short, nil, domain.ErrRejected},
			{"command without a world", noWorld, nil, toolsdomain.ErrNeedsWorld},
			{"world without an address", nowhere, nil, execenv.ErrUnsupported},
			{"root lookup", f.in("lineage", every(everyTenMin, "")), func() { f.roots.err = boom }, boom},
		}
		for _, c := range cases {
			if c.fail != nil {
				c.fail()
			}
			if _, err := f.svc.Create(f.ctx(), c.in); !errors.Is(err, c.want) {
				t.Fatalf("%s: %v, want %v", c.name, err, c.want)
			}
			f.noLiveItem(domain.NewID(c.in.Exec))
		}
		f.roots.err = nil
		ms, err := f.svc.List(f.ctx(), domain.Reach{Owner: owner, Tree: tree})
		if err != nil || len(ms) != 0 {
			t.Fatalf("refusals stored %d monitors: %v", len(ms), err)
		}
	})
}

func TestCreateFencedByTheCallsLease(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.create(f.in("c1", every(everyTenMin, "")))
		in := f.in("c2", every(everyTenMin, ""))
		in.Lease.Gen++
		if _, err := f.svc.Create(f.ctx(), in); !errors.Is(err, store.ErrLeaseLost) {
			t.Fatalf("create under a lost lease: %v", err)
		}
		f.noLiveItem(domain.NewID("c2"))
	})
}

func TestListReachesTreeOrConversation(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.subAgent("t2", "b2")
		own := f.create(f.in("c1", every(everyTenMin, "")))
		f.to(start.Add(time.Second))
		in := f.in("s1", every(everyTenMin, ""))
		in.Branch, in.Tree = "b2", "t2"
		sub := f.create(in)
		old := f.create(f.in("c2", every(everyTenMin, "")))
		if _, err := f.svc.Stop(f.ctx(), domain.Reach{Owner: owner, Tree: tree}, old.ID); err != nil {
			t.Fatal(err)
		}
		recent := f.create(f.in("c3", every(everyTenMin, "")))
		f.to(start.Add(domain.ListEndedWithin + time.Minute))
		if _, err := f.svc.Stop(f.ctx(), domain.Reach{Owner: owner, Tree: tree}, recent.ID); err != nil {
			t.Fatal(err)
		}
		ids := func(r domain.Reach) []domain.ID {
			ms, err := f.svc.List(f.ctx(), r)
			if err != nil {
				t.Fatal(err)
			}
			var out []domain.ID
			for _, m := range ms {
				out = append(out, m.ID)
			}
			return out
		}
		if got := ids(domain.Reach{Owner: owner, Tree: tree}); fmt.Sprint(got) != fmt.Sprint([]domain.ID{own.ID, recent.ID}) {
			t.Fatalf("tree list %v: the active, then those ended within a day", got)
		}
		if got := ids(domain.Reach{Owner: owner, Tree: tree, Root: true}); fmt.Sprint(got) != fmt.Sprint([]domain.ID{own.ID, sub.ID, recent.ID}) {
			t.Fatalf("conversation list %v: the sub-agent's monitor belongs to it", got)
		}
		if got := ids(domain.Reach{Owner: owner, Tree: "t2"}); fmt.Sprint(got) != fmt.Sprint([]domain.ID{sub.ID}) {
			t.Fatalf("sub-agent tree list %v", got)
		}
		if got := ids(domain.Reach{Owner: "o2", Tree: tree, Root: true}); len(got) != 0 {
			t.Fatalf("another owner sees %v", got)
		}
	})
}
