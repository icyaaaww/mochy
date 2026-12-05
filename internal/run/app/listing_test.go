package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// runsByID holds runs by id.
type runsByID map[kernel.RunID]domain.Record

func (f runsByID) Origin(_ context.Context, b kernel.BranchID) (*execapp.SubagentOrigin, error) {
	for _, r := range f {
		if r.Branch == b && r.Lineage.Parent != nil {
			p, ok := f[*r.Lineage.Parent]
			if !ok {
				return nil, nil
			}
			return &execapp.SubagentOrigin{Run: r.Exec(), Owner: r.Owner, Parent: p.Exec(), ParentBranch: p.Branch, ParentTree: p.Tree}, nil
		}
	}
	return nil, nil
}

func (f runsByID) Get(_ context.Context, id kernel.RunID) (domain.Record, error) {
	if r, ok := f[id]; ok {
		return r, nil
	}
	return domain.Record{}, domain.ErrRunNotFound
}

func lineageRun(id kernel.RunID, tree kernel.TreeID, b kernel.BranchID, parent *kernel.RunID, key string) domain.Record {
	kind := domain.KindUser
	if parent != nil {
		kind = domain.KindDelegated
	}
	return domain.Record{ID: id, Owner: "u1", Tree: tree, Branch: b, Kind: kind, AdmitKey: domain.AdmitKey(key),
		Config: domain.ConfigSnapshot{Mode: agentdomain.ModeChat}, State: execdomain.StateLive,
		Lineage: domain.Lineage{Root: "r0", Parent: parent, RootBranch: "b0"}}
}

// A delegated branch's spawn is its parent run's branch with the depth
// below the root run; a missing parent run has none (D-act-11).
func TestSpawn(t *testing.T) {
	t.Parallel()
	r0 := kernel.RunID("r0")
	runs := runsByID{"r0": lineageRun(r0, "t0", "b0", nil, "run-a"), "r1": lineageRun("r1", "t1", "b1", &r0, "")}
	got, err := Spawn(t.Context(), runs, "r1", "c1")
	want := &actdomain.Spawn{ParentTree: "t1", ParentBranch: "b1", RootTree: "t0", Depth: 2, ToolCall: "c1"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("spawn = %#v, %v; want %#v", got, err, want)
	}
	if got, err := Spawn(t.Context(), runs, "r9", "c9"); got != nil || err != nil {
		t.Fatalf("orphan spawn = %#v, %v; want none", got, err)
	}
}

// The walk up a delegation chain is bounded: a chain that loops ends after
// maxLineage levels, and Spawn's depth counts the run's own level in it.
func TestLineageWalkIsBounded(t *testing.T) {
	t.Parallel()
	r1, r2 := kernel.RunID("r1"), kernel.RunID("r2")
	runs := runsByID{"r1": lineageRun(r1, "t1", "b1", &r2, ""), "r2": lineageRun(r2, "t2", "b2", &r1, "")}
	b, tree, n, err := climb(t.Context(), runs, "b1", "t1", maxLineage)
	if err != nil || n != maxLineage || b != "b1" || tree != "t1" {
		t.Fatalf("climb = %s/%s after %d, %v; want b1/t1 after %d", tree, b, n, err, maxLineage)
	}
	s, err := Spawn(t.Context(), runs, "r1", "c1")
	if err != nil || s.Depth != maxLineage {
		t.Fatalf("spawn = %#v, %v; want depth %d", s, err, maxLineage)
	}
}

// A run start names the client runId; run outcomes map to the old
// statuses (D-act-11).
func TestRunListFacts(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := lineageRun("r0", "t0", "b0", nil, "run-a")
	want := actdomain.RunStarted{Branch: "b0", Run: "r0", ClientRun: "run-a", At: at}
	if got := startedFact(r, at); !reflect.DeepEqual(got, want) {
		t.Errorf("run started = %#v; want %#v", got, want)
	}
	for _, tc := range []struct {
		name string
		o    execdomain.Outcome
		want actdomain.RunOutcome
	}{
		{"run stopped", domain.Stopped(), actdomain.OutcomeCancelled},
		{"run interrupted", domain.Failed(runevent.FailureInterrupted), actdomain.OutcomeInterrupted},
		{"budget exhausted", domain.BudgetExhausted(), actdomain.OutcomeFailed},
		{"completed", domain.Completed(), actdomain.OutcomeCompleted},
	} {
		want := actdomain.RunEnded{Branch: "b0", Run: "r0", Outcome: tc.want}
		if got := endedFact(r, tc.o, nil); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v; want %#v", tc.name, got, want)
		}
	}
}
