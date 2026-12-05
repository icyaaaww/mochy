package app_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/monitor/domain"
)

// A sub-agent's monitor shows in the panel of the user's conversation: each
// change the panel sees moves that conversation's tree version.
func TestSubAgentMonitorChangesMoveTheRootVersion(t *testing.T) {
	for _, c := range []struct {
		name   string
		req    domain.Request
		change func(f *fx, m domain.Monitor)
	}{
		{"DeliveringTick", every(everyTenMin, ""), func(f *fx, m domain.Monitor) {
			f.fireAt(m.ID)
			if n := f.notices("b2"); len(n) != 1 || len(f.notices(branch)) != 0 {
				f.t.Fatalf("%d notices on the sub-agent, %d on the root; want the one on the sub-agent", len(n), len(f.notices(branch)))
			}
		}},
		{"CheckError", every(everyMinute, "missing"), func(f *fx, m domain.Monitor) {
			f.fireAt(m.ID)
			if r := f.row(m.ID); r.CheckErrors != 1 || !r.Active() {
				f.t.Fatalf("row after a failed check %+v", r)
			}
		}},
		{"ToolStop", every(everyTenMin, ""), func(f *fx, m domain.Monitor) {
			f.stop(domain.Reach{Owner: owner, Tree: "t2"}, m.ID)
		}},
		{"PanelStop", every(everyTenMin, ""), func(f *fx, m domain.Monitor) {
			f.stop(domain.Reach{Owner: owner, Tree: tree, Root: true}, m.ID)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			both(t, func(t *testing.T, f *fx) {
				f.subAgent("t2", "b2")
				f.world.script("missing", run{code: 127})
				in := f.in("s1", c.req)
				in.Branch, in.Tree = "b2", "t2"
				m := f.create(in)
				before := f.version(tree)
				c.change(f, m)
				if f.version(tree) == before {
					t.Fatal("the change did not move the root tree's version")
				}
			})
		})
	}
}

// stop cancels the monitor id within r or fails the test.
func (f *fx) stop(r domain.Reach, id domain.ID) {
	f.t.Helper()
	got, err := f.svc.Stop(f.ctx(), r, id)
	if err != nil || got.EndReason != domain.EndCancelled {
		f.t.Fatalf("stop within %+v: %s %v", r, got.EndReason, err)
	}
}
