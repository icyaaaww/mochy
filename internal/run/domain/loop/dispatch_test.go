package loop

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

func TestClassifyDispatch(t *testing.T) {
	k := CallKey{"n", 0}
	plain := ToolTraits{}
	asker := ToolTraits{Defers: tool.DeferQuestion}
	delegator := ToolTraits{Defers: tool.DeferDelegation}
	d := func(kind tool.DeferKind) *tool.Deferred { return &tool.Deferred{Kind: kind} }
	tests := []struct {
		name    string
		t       ToolTraits
		o       DispatchOutcome
		want    ActionKind
		wantErr error
	}{
		{"result", plain, DispatchOutcome{IsError: true}, ActResult, nil},
		{"background from any tool", plain, DispatchOutcome{Deferred: d(tool.DeferBackground)}, ActBackground, nil},
		{"question", asker, DispatchOutcome{Deferred: d(tool.DeferQuestion)}, ActAsk, nil},
		{"delegation", delegator, DispatchOutcome{Deferred: d(tool.DeferDelegation)}, ActDelegate, nil},
		{"undeclared question", plain, DispatchOutcome{Deferred: d(tool.DeferQuestion)}, 0, ErrDeferredMismatch},
		{"wrong parking kind", asker, DispatchOutcome{Deferred: d(tool.DeferDelegation)}, 0, ErrDeferredMismatch},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := ClassifyDispatch(k, tc.t, tc.o)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && a.Kind != tc.want {
				t.Fatalf("kind = %v, want %v", a.Kind, tc.want)
			}
		})
	}
}

func TestPlanTakeover(t *testing.T) {
	traits := func(name string) ToolTraits {
		switch name {
		case "read":
			return ToolTraits{Idempotent: true, ConcurrentSafe: true}
		case "exec":
			return ToolTraits{Idempotent: true, ConcurrentSafe: false}
		case "edit":
			return ToolTraits{Idempotent: false, ConcurrentSafe: false}
		case "nonidem_safe":
			return ToolTraits{Idempotent: false, ConcurrentSafe: true}
		case "note":
			return ToolTraits{Idempotent: false, ConcurrentSafe: false}
		case "ask", "use_environment":
			return ToolTraits{Defers: tool.DeferQuestion}
		case "agent":
			return ToolTraits{Idempotent: true, ConcurrentSafe: true, Defers: tool.DeferDelegation}
		}
		return ToolTraits{}
	}
	worldTools := func(c OpenCall) bool {
		return c.Name == "read" || c.Name == "edit" || c.Name == "exec"
	}

	t.Run("basic settled, parking, idempotent and unadopted", func(t *testing.T) {
		v := AttemptView{Open: []OpenCall{
			{Key: CallKey{"n", 0}, Name: "nonidem_safe"},
			{Key: CallKey{"n", 1}, Name: "read"},
			{Key: CallKey{"n", 2}, Name: "ask"},
			{Key: CallKey{"n", 3}, Name: "ask"},
			{Key: CallKey{"n", 4}, Name: "edit"},
			{Key: CallKey{"n", 5}, Name: "edit"},
		}}
		settled := map[CallKey]Settlement{
			{"n", 3}: {Key: CallKey{"n", 3}, Kind: SettleAnswer, Payload: "yes"},
			{"n", 4}: {Key: CallKey{"n", 4}, Kind: SettleAsked, Intent: IntentApproval},
			{"n", 5}: {Key: CallKey{"n", 5}, Kind: SettleTimeout, Intent: IntentApproval},
		}
		adopted := map[CallKey]bool{{"n", 0}: true}
		want := []ActionKind{ActInterrupted, ActRedispatch, ActRedispatch, ActSettled, ActRedispatch, ActDenied}
		got := PlanTakeover(v, traits, worldTools, settled, adopted, nil)
		for i, a := range got {
			if a.Kind != want[i] || a.Key != v.Open[i].Key {
				t.Fatalf("action %d = %+v, want kind %v", i, a, want[i])
			}
		}
	})

	t.Run("unadopted edit behind read redispatches all in order", func(t *testing.T) {
		v := AttemptView{Open: []OpenCall{
			{Key: CallKey{"n", 0}, Name: "read"},
			{Key: CallKey{"n", 1}, Name: "edit"},
			{Key: CallKey{"n", 2}, Name: "exec"},
		}}
		adopted := map[CallKey]bool{{"n", 0}: true}
		want := []ActionKind{ActRedispatch, ActRedispatch, ActRedispatch}
		got := PlanTakeover(v, traits, worldTools, nil, adopted, nil)
		for i, a := range got {
			if a.Kind != want[i] {
				t.Fatalf("action %d = %+v, want %v", i, a, want[i])
			}
		}
	})

	t.Run("interrupted barrier blocks subsequent ordinary and unadmitted parking but preserves live child", func(t *testing.T) {
		v := AttemptView{Open: []OpenCall{
			{Key: CallKey{"n", 0}, Name: "edit"},
			{Key: CallKey{"n", 1}, Name: "exec"},
			{Key: CallKey{"n", 2}, Name: "agent"},
			{Key: CallKey{"n", 3}, Name: "agent"},
		}}
		adopted := map[CallKey]bool{{"n", 0}: true, {"n", 2}: true}
		want := []ActionKind{ActInterrupted, ActInterrupted, ActRedispatch, ActInterrupted}
		got := PlanTakeover(v, traits, worldTools, nil, adopted, nil)
		for i, a := range got {
			if a.Kind != want[i] {
				t.Fatalf("action %d = %+v, want %v", i, a, want[i])
			}
		}
	})

	t.Run("denied use_environment blocks world calls but allows parking and non-world calls", func(t *testing.T) {
		v := AttemptView{Open: []OpenCall{
			{Key: CallKey{"n", 0}, Name: "use_environment"},
			{Key: CallKey{"n", 1}, Name: "use_environment"},
			{Key: CallKey{"n", 2}, Name: "agent"},
			{Key: CallKey{"n", 3}, Name: "read"},
			{Key: CallKey{"n", 4}, Name: "note"},
		}}
		settled := map[CallKey]Settlement{
			{"n", 0}: {Key: CallKey{"n", 0}, Kind: SettleAnswer, Intent: IntentApproval, Approved: false},
		}
		want := []ActionKind{ActDenied, ActRedispatch, ActRedispatch, ActInterrupted, ActRedispatch}
		got := PlanTakeover(v, traits, worldTools, settled, nil, nil)
		for i, a := range got {
			if a.Kind != want[i] {
				t.Fatalf("action %d = %+v, want %v", i, a, want[i])
			}
		}
	})

	t.Run("prior committed env denial blocks open world calls", func(t *testing.T) {
		v := AttemptView{Open: []OpenCall{
			{Key: CallKey{"n", 1}, Name: "read"},
			{Key: CallKey{"n", 2}, Name: "note"},
		}}
		prior := map[CallKey]bool{{"n", 1}: true, {"n", 2}: true}
		want := []ActionKind{ActInterrupted, ActRedispatch}
		got := PlanTakeover(v, traits, worldTools, nil, nil, prior)
		for i, a := range got {
			if a.Kind != want[i] {
				t.Fatalf("action %d = %+v, want %v", i, a, want[i])
			}
		}
	})
}

func TestPlanResumeAndResultText(t *testing.T) {
	k := CallKey{"n", 0}
	tests := []struct {
		name     string
		s        Settlement
		wantKind ActionKind
		wantText string
	}{
		{"answer", Settlement{Key: k, Kind: SettleAnswer, Payload: "blue"}, ActSettled, "blue"},
		{"timeout tells the model", Settlement{Key: k, Kind: SettleTimeout}, ActSettled, TextUnanswered},
		{"withdrawn tells the model", Settlement{Key: k, Kind: SettleCancelled}, ActSettled, TextUnanswered},
		{"timeout keeps the settler's text", Settlement{Key: k, Kind: SettleTimeout, Payload: "No response: away"}, ActSettled,
			"No response: away"},
		{"superseded keeps the settler's text", Settlement{Key: k, Kind: SettleCancelled, Payload: "No answer: new message"},
			ActSettled, "No answer: new message"},
		{"approved runs again", Settlement{Key: k, Kind: SettleAnswer, Intent: IntentApproval, Approved: true}, ActRedispatch, ""},
		{"refused is denied", Settlement{Key: k, Kind: SettleAnswer, Intent: IntentApproval}, ActDenied, TextDenied},
		{"refusal keeps the settler's text", Settlement{Key: k, Kind: SettleAnswer, Intent: IntentApproval, Payload: "declined"},
			ActDenied, "declined"},
		{"unanswered approval keeps the settler's text", Settlement{Key: k, Kind: SettleTimeout, Intent: IntentApproval,
			Payload: "did not answer"}, ActDenied, "did not answer"},
		{"delegation result", Settlement{Key: k, Kind: SettleDelegation, Payload: "child done"}, ActSettled, "child done"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := PlanResume(tc.s)
			if a.Kind != tc.wantKind {
				t.Fatalf("kind = %v, want %v", a.Kind, tc.wantKind)
			}
			if text, _, ok := ResultOf(a); ok != (tc.wantText != "") || text != tc.wantText {
				t.Fatalf("text = %q ok = %v, want %q", text, ok, tc.wantText)
			}
		})
	}
}

func TestCloseOnCancel(t *testing.T) {
	v := AttemptView{Open: []OpenCall{{Key: CallKey{"n", 0}}, {Key: CallKey{"n", 1}}}}
	for _, a := range CloseOnCancel(v) {
		if text, isErr, ok := ResultOf(a); a.Kind != ActCancelled || !ok || !isErr || text != TextCancelled {
			t.Fatalf("action = %+v", a)
		}
	}
}
