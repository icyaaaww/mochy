package loop_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/cloudwego/eino/schema"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// The mount approvals of one round's parallel calls, with the inbox and the
// settlements the server uses: one card at a time, a decision shared by
// the calls of the same machine, the next machine asked only once the
// previous call's result is committed; one answer per card always lets the
// run end.

var principal = kernel.Principal{Owner: "o1"}

// approvals is the harness reading settlements from the inbox, as the
// server does.
type approvals struct{ *harness }

func withApprovals(h *harness) approvals {
	h.ports = func(p *app.Ports) {
		p.Settlements = app.Settlements{Inbox: h.mem.d.Stores.Inbox, Exec: h.mem.d.Exec}
		p.Worlds = mountWorld{h}
	}
	return approvals{h}
}

// mountWorld is environment's ResolveWorld for a branch without focus
// whose owner has paired machine m1 only: the mount waits for the latest
// approval of m1 on the branch to be granted.
type mountWorld struct{ h *harness }

func (w mountWorld) Do(ctx context.Context, b kernel.BranchID) (execenv.World, error) {
	_, st, err := w.h.mem.d.Stores.Questions().LatestApproval(ctx, "o1", b, "m1")
	if err != nil || st.Status == inboxdomain.ApprovalApproved {
		return nil, err
	}
	return nil, &envapp.ErrAwaitingApproval{Subject: envdomain.ApprovalSubject{Owner: "o1", Branch: b, Machine: "m1"}}
}

// cards are the run's approval cards the user sees now.
func (h approvals) cards() []inboxdomain.Question {
	h.t.Helper()
	qs, err := h.mem.d.Stores.Questions().PendingUnder(h.t.Context(), principal, "r1")
	if err != nil {
		h.t.Fatal(err)
	}
	return qs
}

func verdict(allow bool) inboxdomain.Answer {
	v := inboxdomain.Deny()
	if allow {
		v = inboxdomain.Approve(inboxdomain.ScopeSession)
	}
	return inboxdomain.Answer{Verdict: &v}
}

// answer answers the one card the user sees and returns it.
func (h approvals) answer(allow bool) inboxdomain.Question {
	h.t.Helper()
	qs := h.cards()
	if len(qs) != 1 {
		h.t.Fatalf("%d cards, want one", len(qs))
	}
	if _, err := h.mem.d.Stores.Questions().Answer(h.t.Context(), principal, qs[0].ID(), verdict(allow)); err != nil {
		h.t.Fatal(err)
	}
	return qs[0]
}

// answerOnSight answers the first card as soon as it is committed, before
// the loop's next write: a user who answers while the round's later calls
// are still asking.
func (h approvals) answerOnSight(allow bool) {
	answered := false
	h.db = hookTx(func(int) error {
		if answered {
			return nil
		}
		qs, err := h.mem.d.Stores.Questions().PendingUnder(context.Background(), principal, "r1")
		if err != nil || len(qs) == 0 {
			return err
		}
		answered = true
		_, err = h.mem.d.Stores.Questions().Answer(context.Background(), principal, qs[0].ID(), verdict(allow))
		return err
	})
}

// toolResults are the committed tool results by call id.
func (h approvals) toolResults() map[string][]string {
	out := map[string][]string{}
	for _, n := range h.mem.Nodes() {
		if n.Msg.Role == schema.Tool {
			out[n.Msg.ToolCallID] = append(out[n.Msg.ToolCallID], n.Msg.Content)
		}
	}
	return out
}

// Port of TestMountApprovalSameMachineCallsShareOneDecision,
// TestMountApprovalIntegration_SameMachineSharesDecisionAfterRestart and
// TestQuestionApprovalSiblingSharesEarlyDecision: two calls of one round
// that need the same machine show one card, whether the user answers it
// after both asked or while the second is asking; the one answer lets both
// run (or refuses both), each result once.
func TestParallelCallsShareOneMountApproval(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		for _, early := range []bool{false, true} {
			for _, allow := range []bool{true, false} {
				name := map[bool]string{false: "answered after both asked", true: "answered while the second asks"}[early] +
					map[bool]string{true: "/allow", false: "/deny"}[allow]
				t.Run(name, func(t *testing.T) {
					h := withApprovals(newHarness(t, turn{calls: []schema.ToolCall{call("a", "write", "{}"), call("b", "write", "{}")},
						stop: "tool_calls"}))
					h.tool("write", worldly, reply("written"))
					if early {
						h.answerOnSight(allow)
					}
					h.mustDrive(app.Parked)
					if !early {
						h.answer(allow)
					} else if n := len(h.cards()); n != 0 {
						t.Fatalf("%d cards after the one answer, want none: the second call shares the decision", n)
					}
					h.model.turns = []turn{{text: "done", stop: "stop"}}
					h.mustDrive(app.Ended)
					got := h.toolResults()
					if len(got["a"]) != 1 || !slices.Equal(got["a"], got["b"]) {
						t.Fatalf("results %v, want each call one and the same result", got)
					}
					if ran := h.execCount("write"); allow && (ran != 2 || got["a"][0] != "written") || !allow && ran != 0 {
						t.Fatalf("write ran %d times, results %v", ran, got)
					}
				})
			}
		}
	})
}

// Port of TestMountApprovalIntegration_RecoversAfterMountBeforeResult for
// the shared decision: the attempt resuming the two calls ran them but
// died before either result was committed; the next one runs them again
// from the same answer, asks nothing, and writes each result once.
func TestSharedApprovalResumesAfterAttemptDied(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := withApprovals(newHarness(t, turn{calls: []schema.ToolCall{
			call("a", "use", `{"machine":"m1"}`), call("b", "use", `{"machine":"m1"}`)}, stop: "tool_calls"}))
		h.tool("use", switcher, switching(h))
		h.answerOnSight(true)
		h.mustDrive(app.Parked)
		ran := h.execCount("use")
		h.db = hookTx(func(int) error {
			if h.execCount("use") > ran {
				return errDied
			}
			return nil
		})
		if _, err := h.drive(context.Background(), false); !errors.Is(err, errDied) {
			t.Fatalf("resuming attempt: %v, want it to die on its result write", err)
		}
		if got := h.toolResults(); len(got) != 0 {
			t.Fatalf("results %v committed by the attempt that died", got)
		}
		h.db = nil
		h.model.turns = []turn{{text: "done", stop: "stop"}}
		h.mustDrive(app.Ended)
		got := h.toolResults()
		if !slices.Equal(got["a"], []string{"switched to m1"}) || !slices.Equal(got["b"], []string{"switched to m1"}) || len(h.cards()) != 0 {
			t.Fatalf("results %v, %d cards; want each call's result once and nothing asked again", got, len(h.cards()))
		}
	})
}

var errDied = errors.New("process died")

// switching is a use_environment-like tool: it asks for the mount of the
// machine its args name until its own call's approval was granted.
func switching(h approvals) toolFunc {
	return func(ctx context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
		var in struct{ Machine string }
		if err := json.Unmarshal([]byte(inv.Args), &in); err != nil {
			return toolrt.Outcome{}, err
		}
		_, st, err := h.mem.d.Stores.Questions().CallApproval(ctx, inv.Run, inv.Pos)
		if err != nil {
			return toolrt.Outcome{}, err
		}
		if st.Status == inboxdomain.ApprovalApproved {
			return reply("switched to "+in.Machine)(ctx, inv)
		}
		d, err := inboxapp.ApprovalDeferred(inv.Exec, inv.Pos, in.Machine)
		return toolrt.Outcome{Deferred: &d}, err
	}
}

var switcher = tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, Defers: tool.DeferQuestion}

// Port of TestDifferentMachineApprovalsAreDeferredUntilPriorToolResult and
// TestMountApprovalIntegration_DeferredMachinesRestoreSerially: two calls
// of one round asking for different machines show one card at a time.
// The second machine is asked only after the first call's result is
// committed, even when the first card was answered before the second call
// asked; once both are answered each call has its result once.
func TestParallelCallsAskOtherMachinesInTurn(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		for _, early := range []bool{false, true} {
			t.Run(map[bool]string{false: "answered after both asked", true: "answered while the second asks"}[early], func(t *testing.T) {
				h := withApprovals(newHarness(t, turn{calls: []schema.ToolCall{
					call("a", "use", `{"machine":"m1"}`), call("b", "use", `{"machine":"m2"}`)}, stop: "tool_calls"}))
				h.tool("use", switcher, switching(h))
				if early {
					h.answerOnSight(true)
				}
				h.mustDrive(app.Parked)
				if early {
					if n := len(h.cards()); n != 0 {
						t.Fatalf("%d cards before the first call's result, want none", n)
					}
				} else if first := h.answer(true); first.Subject() != "m1" {
					t.Fatalf("first card asks for %s, want m1", first.Subject())
				}
				h.mustDrive(app.Parked)
				if got := h.toolResults(); !slices.Equal(got["a"], []string{"switched to m1"}) || len(got["b"]) != 0 {
					t.Fatalf("results %v, want the first call's result before the second card", got)
				}
				if second := h.answer(true); second.Subject() != "m2" {
					t.Fatalf("second card asks for %s, want m2", second.Subject())
				}
				h.model.turns = []turn{{text: "done", stop: "stop"}}
				h.mustDrive(app.Ended)
				got := h.toolResults()
				if !slices.Equal(got["a"], []string{"switched to m1"}) || !slices.Equal(got["b"], []string{"switched to m2"}) {
					t.Fatalf("results %v, want each call's result once", got)
				}
			})
		}
	})
}

// The calls of one round that ask run beside each other, eino starting all
// but the first on goroutines of their own; still each asks in call order,
// so the cards come one machine at a time in the order the model called
// them.
func TestParallelCallsAskInCallOrder(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		machines := []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9", "m10", "m11", "m12", "m13", "m14", "m15", "m16"}
		var calls []schema.ToolCall
		for i, m := range machines {
			calls = append(calls, call(fmt.Sprintf("c%d", i), "use", `{"machine":"`+m+`"}`))
		}
		h := withApprovals(newHarness(t, turn{calls: calls, stop: "tool_calls"}))
		h.tool("use", switcher, switching(h))
		for _, m := range machines {
			h.mustDrive(app.Parked)
			if card := h.answer(true); card.Subject() != m {
				t.Fatalf("card asks for %s, want %s", card.Subject(), m)
			}
		}
		h.model.turns = []turn{{text: "done", stop: "stop"}}
		h.mustDrive(app.Ended)
		got := h.toolResults()
		for i, m := range machines {
			if id := fmt.Sprintf("c%d", i); !slices.Equal(got[id], []string{"switched to " + m}) {
				t.Fatalf("results %v, want each call's result once", got)
			}
		}
	})
}
