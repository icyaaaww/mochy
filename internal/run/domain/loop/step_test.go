package loop

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestNextStep(t *testing.T) {
	open := AttemptView{Run: "r", Open: []OpenCall{{Key: CallKey{"a", 0}}, {Key: CallKey{"a", 1}}}, LastRole: wire.RoleAssistant, LastRun: "r"}
	ownEnd := AttemptView{Run: "r", Committed: 1, LastRole: wire.RoleAssistant, LastRun: "r", LastNode: "a", Started: true}
	afterUser := AttemptView{Run: "r", LastRole: wire.RoleUser, LastRun: "r", LastNode: "u", Started: true}
	afterTool := AttemptView{Run: "r", Committed: 1, LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}
	fresh := AttemptView{Run: "r2", LastRole: wire.RoleAssistant, LastRun: "r", LastNode: "a"}
	cut := open
	cut.CutRun = "r"
	pending := []InputItem{{ID: "late", Seq: 9}, {ID: "early", Seq: 3}}
	both := map[CallKey]bool{{"a", 0}: true, {"a", 1}: true}
	tests := []struct {
		name      string
		v         AttemptView
		in        StepInput
		want      StepKind
		wantOut   OutcomeKind
		wantCalls []CallKey
	}{
		{"stop wins over everything", open, StepInput{StopRequested: true, Dispatched: both}, StepCancel, "", nil},
		{"undispatched open calls dispatch", open, StepInput{Dispatched: map[CallKey]bool{{"a", 0}: true}}, StepDispatch, "", []CallKey{{"a", 1}}},
		{"all dispatched park", open, StepInput{Dispatched: both, Pending: pending}, StepPark, OutcomeParked, nil},
		{"pending claimed with no open call", afterTool, StepInput{Pending: pending}, StepClaim, "", nil},
		{"own end turn leaves pending input to the wake run", ownEnd, StepInput{LastStop: StopEndTurn, Pending: pending}, StepFinish, OutcomeDone, nil},
		{"own end turn finishes", ownEnd, StepInput{LastStop: StopEndTurn}, StepFinish, OutcomeDone, nil},
		{"own empty turn finishes", afterUser, StepInput{EmptyTurn: true}, StepFinish, OutcomeDone, nil},
		{"empty turn leaves pending input to the wake run", afterUser, StepInput{EmptyTurn: true, Pending: pending}, StepFinish, OutcomeDone, nil},
		{"own cut round fails before dispatch", cut, StepInput{LastStop: StopLength, Pending: pending}, StepFinish, OutcomeFailed, nil},
		{"own empty cut turn fails", afterUser, StepInput{EmptyTurn: true, LastStop: StopFiltered, Pending: pending}, StepFinish, OutcomeFailed, nil},
		{"another run's cut round is continued", AttemptView{Run: "r2", CutRun: "r", LastRole: wire.RoleAssistant, LastRun: "r"}, StepInput{Injected: true}, StepCall, "", nil},
		{"after user input call", afterUser, StepInput{}, StepCall, "", nil},
		{"run's first boundary claims", fresh, StepInput{}, StepClaim, "", nil},
		{"another run's answer is continued", fresh, StepInput{Injected: true}, StepCall, "", nil},
		{"budget exhausted", AttemptView{Run: "r", Committed: MaxRounds, LastRole: wire.RoleTool}, StepInput{Pending: pending}, StepFinish, OutcomeBudgetExhausted, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NextStep(tc.v, tc.in)
			if s.Kind != tc.want || s.Outcome.Kind != tc.wantOut {
				t.Fatalf("step = %+v, want kind %v outcome %q", s, tc.want, tc.wantOut)
			}
			if tc.wantCalls != nil && !slices.Equal(s.Calls, tc.wantCalls) {
				t.Fatalf("calls = %v, want %v", s.Calls, tc.wantCalls)
			}
		})
	}
}

func TestParkListsWaiting(t *testing.T) {
	v := AttemptView{Run: "r", Open: []OpenCall{{Key: CallKey{"a", 0}}}}
	s := NextStep(v, StepInput{Dispatched: map[CallKey]bool{{"a", 0}: true}})
	if !slices.Equal(s.Outcome.Waiting, []CallKey{{"a", 0}}) {
		t.Fatalf("waiting = %v", s.Outcome.Waiting)
	}
}

func TestPlanClaimOrdersBySeq(t *testing.T) {
	in := []InputItem{{ID: "c", Seq: 5}, {ID: "a", Seq: 1}, {ID: "b", Seq: 3}}
	p := PlanClaim(in)
	var ids []string
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Fatalf("order = %v", ids)
	}
	if in[0].ID != "c" {
		t.Fatal("PlanClaim reordered its input")
	}
}

// The run's first boundary claims with First set, items or not; a later
// boundary claims only items, without it.
func TestClaimAtFirstBoundary(t *testing.T) {
	fresh := AttemptView{Run: "r", LastRole: wire.RoleUser, LastNode: "u"}
	started := fresh
	started.Started = true
	pending := []InputItem{{ID: "a", Seq: 1}}
	tests := []struct {
		name      string
		v         AttemptView
		in        StepInput
		want      StepKind
		wantFirst bool
		wantItems int
	}{
		{"first, nothing pending", fresh, StepInput{}, StepClaim, true, 0},
		{"first, pending", fresh, StepInput{Pending: pending}, StepClaim, true, 1},
		{"first after injection, pending", fresh, StepInput{Pending: pending, Injected: true}, StepClaim, true, 1},
		{"first after injection, nothing pending", fresh, StepInput{Injected: true}, StepCall, false, 0},
		{"started, pending", started, StepInput{Pending: pending}, StepClaim, false, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NextStep(tc.v, tc.in)
			if s.Kind != tc.want || s.Claim.First != tc.wantFirst || len(s.Claim.Items) != tc.wantItems {
				t.Fatalf("step = %+v, want kind %v first %v items %d", s, tc.want, tc.wantFirst, tc.wantItems)
			}
		})
	}
}

// An empty response cut short fails with its finish reason's failure,
// anchored on the last node.
func TestEmptyCutTurnOutcome(t *testing.T) {
	v := AttemptView{Run: "r", LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}
	o := NextStep(v, StepInput{EmptyTurn: true, LastStop: StopLength, LastFinish: "length"}).Outcome
	if o.Kind != OutcomeFailed || o.Failure != agui.FailureOutputTruncated || o.Reason != TextOutputTruncated || o.Anchor != "t" || o.Finish != "length" {
		t.Fatalf("outcome = %+v", o)
	}
}

// A cut round fails with the failure of its finish reason; rebuilt after a
// crash, without one, it fails interrupted. Its calls are never dispatched.
func TestCutRoundOutcome(t *testing.T) {
	v := AttemptView{Run: "r", CutRun: "r", Open: []OpenCall{{Key: CallKey{"a", 0}}}, LastRole: wire.RoleAssistant, LastRun: "r", LastNode: "a"}
	tests := []struct {
		name    string
		in      StepInput
		failure FailureKind
		finish  string
		reason  string
	}{
		{"truncated", StepInput{LastStop: StopLength, LastFinish: "max_tokens"}, agui.FailureOutputTruncated, "max_tokens", "输出达到上限被截断"},
		{"filtered", StepInput{LastStop: StopFiltered, LastFinish: "SAFETY"}, agui.FailureContentFiltered, "SAFETY", "输出被提前终止（SAFETY）"},
		{"rebuilt", StepInput{}, agui.FailureInterrupted, "", "服务端内部错误"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := NextStep(v, tc.in).Outcome
			if o.Kind != OutcomeFailed || o.Failure != tc.failure || o.Finish != tc.finish || o.Reason != tc.reason || o.Anchor != "a" {
				t.Fatalf("outcome = %+v", o)
			}
		})
	}
}
