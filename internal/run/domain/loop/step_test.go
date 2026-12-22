package loop

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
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
		{"another run's cut round is continued", AttemptView{Run: "r2", CutRun: "r", LastRole: wire.RoleAssistant, LastRun: "r"}, StepInput{}, StepCall, "", nil},
		{"after user input call", afterUser, StepInput{}, StepCall, "", nil},
		{"fresh boundary without pending calls directly", fresh, StepInput{}, StepCall, "", nil},
		{"fresh boundary with pending claims", fresh, StepInput{Pending: pending}, StepClaim, "", nil},
		{"continues calling past 200 committed rounds", AttemptView{Run: "r", Committed: 250, LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}, StepInput{}, StepCall, "", nil},
		{"claims pending past 200 committed rounds", AttemptView{Run: "r", Committed: 250, LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}, StepInput{Pending: pending}, StepClaim, "", nil},
		{"bounded run finishes on final assistant reply", AttemptView{Run: "r", MaxRounds: 200, Committed: 200, LastRole: wire.RoleAssistant, LastRun: "r", LastNode: "a", Started: true}, StepInput{LastStop: StopEndTurn}, StepFinish, OutcomeDone, nil},
		{"bounded run exhausts budget after final tool round", AttemptView{Run: "r", MaxRounds: 200, Committed: 200, LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}, StepInput{}, StepFinish, OutcomeBudgetExhausted, nil},
		{"bounded run exhausts budget instead of claiming pending input", AttemptView{Run: "r", MaxRounds: 200, Committed: 200, LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}, StepInput{Pending: pending}, StepFinish, OutcomeBudgetExhausted, nil},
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

// StepClaim triggers only when pending inputs are waiting.
func TestClaimOnlyWhenPending(t *testing.T) {
	fresh := AttemptView{Run: "r", LastRole: wire.RoleUser, LastNode: "u"}
	started := fresh
	started.Started = true
	pending := []InputItem{{ID: "a", Seq: 1}}
	tests := []struct {
		name      string
		v         AttemptView
		in        StepInput
		want      StepKind
		wantItems int
	}{
		{"fresh, nothing pending", fresh, StepInput{}, StepCall, 0},
		{"fresh, pending", fresh, StepInput{Pending: pending}, StepClaim, 1},
		{"started, nothing pending", started, StepInput{}, StepCall, 0},
		{"started, pending", started, StepInput{Pending: pending}, StepClaim, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NextStep(tc.v, tc.in)
			if s.Kind != tc.want || len(s.Claim.Items) != tc.wantItems {
				t.Fatalf("step = %+v, want kind %v items %d", s, tc.want, tc.wantItems)
			}
		})
	}
}

// An empty response cut short fails with its finish reason's failure,
// anchored on the last node.
func TestEmptyCutTurnOutcome(t *testing.T) {
	v := AttemptView{Run: "r", LastRole: wire.RoleTool, LastRun: "r", LastNode: "t", Started: true}
	o := NextStep(v, StepInput{EmptyTurn: true, LastStop: StopLength, LastFinish: "length"}).Outcome
	if o.Kind != OutcomeFailed || o.Failure != runevent.FailureOutputTruncated || o.Reason != TextOutputTruncated || o.Anchor != "t" || o.Finish != "length" {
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
		{"truncated", StepInput{LastStop: StopLength, LastFinish: "max_tokens"}, runevent.FailureOutputTruncated, "max_tokens", "输出达到上限被截断"},
		{"filtered", StepInput{LastStop: StopFiltered, LastFinish: "SAFETY"}, runevent.FailureContentFiltered, "SAFETY", "输出被提前终止（SAFETY）"},
		{"rebuilt", StepInput{}, runevent.FailureInterrupted, "", "服务端内部错误"},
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

func TestBudgetExhaustedOutcome(t *testing.T) {
	o := BudgetExhausted(AttemptView{Run: "r", LastNode: "t"})
	if o.Kind != OutcomeBudgetExhausted || o.Stop != StopBudgetExhausted || o.Failure != runevent.FailureBudgetExhausted || o.Anchor != "t" || o.Reason == "" {
		t.Fatalf("outcome = %+v", o)
	}
}
