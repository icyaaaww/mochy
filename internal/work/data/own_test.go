package data_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/work/domain"
)

// testOwnEnd: a kind with an own attempt end gets it instead of the hooks
// on the ends its handler returns; a takeover, a timeout and the move to
// Dead still run the hooks and not the own end.
func testOwnEnd(t *testing.T, f *fx) {
	kinds := func(es []domain.AttemptEnded) []domain.OutcomeKind {
		var out []domain.OutcomeKind
		for _, e := range es {
			out = append(out, e.Outcome.Kind)
		}
		return out
	}
	end := func(id domain.ItemID, out domain.Outcome) {
		t.Helper()
		a := f.acquire(t, id, "")
		if _, err := f.st.End(t.Context(), a.No, a.Lease, out, f.clock.Now(), specs["owned"]); err != nil {
			t.Fatalf("End %v: %v", out.Kind, err)
		}
	}
	done := f.enqueue(t, "owned", "done")
	end(done, succeeded())
	if got := kinds(f.ownFor(done)); len(got) != 1 || got[0] != domain.OutcomeSucceeded {
		t.Fatalf("own ends %v, want one Succeeded", got)
	}
	if got := f.endedFor(done); len(got) != 0 {
		t.Fatalf("hooks ran on the handler's end: %+v", got)
	}

	timed := f.enqueue(t, "owned", "timed")
	end(timed, domain.Outcome{Kind: domain.OutcomeTimedOut})
	if got := kinds(f.endedFor(timed)); len(got) != 1 || got[0] != domain.OutcomeTimedOut || len(f.ownFor(timed)) != 0 {
		t.Fatalf("timeout: hooks %v own %v, want the hooks only", got, kinds(f.ownFor(timed)))
	}

	taken := f.enqueue(t, "owned", "taken")
	f.acquire(t, taken, "A")
	f.kill(t, "A")
	end(taken, domain.Outcome{Kind: domain.OutcomeFailed, Class: "x"})
	if got := kinds(f.endedFor(taken)); len(got) != 2 || got[0] != domain.OutcomeAbandoned || got[1] != domain.OutcomeFailed {
		t.Fatalf("takeover then a failure into Dead: hooks %v, want Abandoned then the failure", got)
	}
	if st := f.state(t, taken); st != domain.Dead {
		t.Fatalf("state %v, want Dead", st)
	}
	if got := f.ownFor(taken); len(got) != 0 {
		t.Fatalf("own end ran on work's own ends: %+v", got)
	}
}
