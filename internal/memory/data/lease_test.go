package data_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// summaryBy is a valid summary whose profile line names who, so a test can
// tell which consolidation wrote it.
func summaryBy(who string) string { return strings.Replace(validSummary, "A user.", who, 1) }

// rootState is the memory root's files with their entry tokens, and how many
// writes it took so far.
func (c *cloud) rootState() (tokens map[string]string, writes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.tokens), len(c.written)
}

// A consolidation that is no longer the item's attempt before its push
// writes nothing to the memory root and does not end its work item: the
// item is left to the next attempt, whose result is never overwritten by the
// one that lost. The attempt stops being current while its agent runs, either
// because its deadline passed (work cancels the attempt with ErrTimedOut
// and ends it TimedOut; the agent here keeps running, as one that ignores
// its ctx would) or because the next attempt has already claimed and
// finished the item. The check before the push is the only thing between
// the agent and the user's files, and a late End of the stale attempt is
// refused too.
func TestConsolidationLosesLeaseBeforePush(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		for _, tc := range []struct {
			name      string
			takenOver bool
			want      workdomain.OutcomeKind
			class     string // the failure class an operator reads on a failed attempt
			staleEnd  error
		}{
			{"deadline passed", false, workdomain.OutcomeFailed, app.ReasonAgent, workdomain.ErrStaleAttempt},
			{"claimed and finished by the next attempt", true, workdomain.OutcomeYielded, "", store.ErrLeaseLost},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFx(t, db)
				f.enable(true)
				f.userRun("a", "r1", "x")
				f.run(app.KindGenerate)
				in, ok := f.claim(app.KindConsolidate)
				if !ok {
					t.Fatal("no consolidation")
				}
				spec, _ := f.reg.Spec(app.KindConsolidate)
				ctx, cancel := context.WithCancelCause(f.ctx())
				defer cancel(nil)

				var before map[string]string
				var beforeWrites, agents int
				f.models.consolidate = func(_ context.Context, w *domain.Workspace, _ string) error {
					agents++
					if agents == 2 { // the attempt that follows
						return w.Write(f.ctx(), domain.SummaryFile, []byte(summaryBy("next")))
					}
					if tc.takenOver {
						must(t, "time out the attempt", f.endTimedOut(in, spec))
						f.advance(2 * time.Hour)
						if out, ok := f.run(app.KindConsolidate); !ok || out.Kind != workdomain.OutcomeSucceeded {
							t.Fatalf("the next attempt: %+v, ran %v", out, ok)
						}
					} else {
						cancel(workapp.ErrTimedOut)
						must(t, "time out the attempt", f.endTimedOut(in, spec))
					}
					before, beforeWrites = f.cloud.rootState()
					return w.Write(f.ctx(), domain.SummaryFile, []byte(summaryBy("late")))
				}

				out := f.svc.Consolidate(ctx, in)
				if out.Kind != tc.want || out.Class != tc.class {
					t.Fatalf("outcome %+v, want kind %v class %q", out, tc.want, tc.class)
				}
				after, afterWrites := f.cloud.rootState()
				if !maps.Equal(after, before) || afterWrites != beforeWrites {
					t.Fatalf("the stale attempt changed the memory root: %v (%d writes) -> %v (%d writes)", before, beforeWrites, after, afterWrites)
				}
				summary, has := f.cloud.get(domain.SummaryFile)
				if tc.takenOver != has || (has && summary != summaryBy("next")) {
					t.Fatalf("summary %q (present %v), want the next attempt's only when it ran", summary, has)
				}

				if _, err := f.work.End(f.ctx(), in.No, in.Lease, out, f.clock.Now(), spec); !errors.Is(err, tc.staleEnd) {
					t.Fatalf("End of the stale attempt = %v, want %v", err, tc.staleEnd)
				}
				item, records, err := f.work.Get(f.ctx(), workapp.RefID(in.ItemID))
				must(t, "item", err)
				if tc.takenOver {
					if item.State() != workdomain.Succeeded || len(records) != 2 || records[0].Outcome.Kind != workdomain.OutcomeTimedOut ||
						records[1].Outcome.Kind != workdomain.OutcomeSucceeded || records[1].LeaseGen != in.Lease.Gen+1 {
						t.Fatalf("item %v, records %+v: want the next attempt's success to stand", item.State(), records)
					}
					return
				}
				if item.State() != workdomain.Scheduled || len(records) != 1 || records[0].Outcome.Kind != workdomain.OutcomeTimedOut {
					t.Fatalf("item %v, records %+v: want the item left scheduled for the next attempt", item.State(), records)
				}
				f.advance(2 * time.Hour)
				if out, ok := f.run(app.KindConsolidate); !ok || out.Kind != workdomain.OutcomeSucceeded {
					t.Fatalf("the next attempt: %+v, ran %v", out, ok)
				}
				if got, _ := f.cloud.get(domain.SummaryFile); got != summaryBy("next") {
					t.Fatalf("the next attempt published %q", got)
				}
			})
		}
	})
}

// endTimedOut ends attempt in as the claim loop does when its deadline has
// passed.
func (f *fx) endTimedOut(in workapp.AttemptInput, spec workdomain.KindSpec) error {
	_, err := f.work.End(f.ctx(), in.No, in.Lease, workdomain.Outcome{Kind: workdomain.OutcomeTimedOut}, f.clock.Now(), spec)
	return err
}
