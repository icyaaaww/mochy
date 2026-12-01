package loop

import (
	"encoding/json"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
)

// MaxRounds is the round budget of one run.
const MaxRounds = 200

// CallKey is the identity of a tool call: the assistant node that made it
// and its ordinal among that node's calls. It is stable across gens and
// runs and is the idempotency key of results, settlements and parking.
type CallKey struct {
	Node    kernel.NodeID
	Ordinal int
}

// Pos is the call position shared with tools and replay.
func (k CallKey) Pos() tool.Pos { return tool.Pos{Path: string(k.Node), Index: k.Ordinal} }

// CallID is the tool-call id of call k in run and inbox terms: the
// question of a call is inbox's QuestionIDFor(run, CallID(k)), and a park
// names its calls by it.
func CallID(k CallKey) string { return k.Pos().CallID() }

// ExecOf is the execution of call k in run.
func ExecOf(run kernel.RunID, k CallKey) kernel.ExecID {
	return kernel.DeriveExecID(string(run), k.Pos())
}

// AttemptRef is the stream an attempt writes under: its run and lease.
type AttemptRef struct {
	Run   kernel.RunID
	Lease kernel.LeaseRef
}

// StopReason is why a model call ended.
type StopReason string

const (
	StopEndTurn         StopReason = "end_turn"
	StopToolUse         StopReason = "tool_use"
	StopLength          StopReason = "length"
	StopFiltered        StopReason = "filtered"
	StopCancelled       StopReason = "cancelled"
	StopBudgetExhausted StopReason = "budget_exhausted"
	StopFailed          StopReason = "failed"
)

// CallShape is what the rules need of one call the model made. Index is
// its position in the model's stream; Complete is a call that names its
// tool (its arguments are the tool's to judge).
type CallShape struct {
	Index    int
	WireID   string
	Name     string
	Complete bool
}

// RoundShape is the projection of one model response. Finish is the
// provider's finish reason as reported.
type RoundShape struct {
	Calls  []CallShape
	Stop   StopReason
	Finish string
}

// TokenUsage is what the upstream reported for one request.
type TokenUsage struct {
	Prompt, Completion int
}

// ToolTraits are the traits the loop reads, projected from tool.Traits.
type ToolTraits struct {
	Idempotent     bool
	ConcurrentSafe bool
	Defers         tool.DeferKind
}

// Parks reports whether a call of this tool may park the run.
func (t ToolTraits) Parks() bool {
	return t.Defers == tool.DeferQuestion || t.Defers == tool.DeferDelegation || t.Defers == tool.DeferSessionMessage
}

// TraitsOf projects tool traits. ConcurrentSafe defaults to false when unset
// (fail-closed).
func TraitsOf(t tool.Traits) ToolTraits {
	return ToolTraits{
		Idempotent:     t.Idempotent.Bool(),
		ConcurrentSafe: t.ConcurrentSafe.Bool(),
		Defers:         t.Defers,
	}
}

// DispatchOutcome is what a tool call ended with, without its content.
type DispatchOutcome struct {
	IsError  bool
	Spill    *tool.SpillRef
	Deferred *tool.Deferred
}

// SettleKind is the source of a persisted settlement.
type SettleKind string

const (
	SettleAnswer     SettleKind = "answer"
	SettleTimeout    SettleKind = "timeout"
	SettleCancelled  SettleKind = "cancelled"
	SettleAsked      SettleKind = "asked"
	SettleDelegation SettleKind = "delegation"
	// SettleMoved: the delegated child went to the background; the call
	// settles with a receipt and the child's result arrives as a notice.
	SettleMoved SettleKind = "moved"
)

// Intent is what a question is about.
type Intent string

const (
	IntentQuestion Intent = "question"
	IntentApproval Intent = "approval"
)

// Settlement is a persisted resolution of a parked call. An empty Kind
// means not settled. Approved is the verdict of an answered approval.
// Settlement is a parked call's outcome. Payload is the result text the
// model reads. Display is the result node's display metadata (a settled
// question's card) and Status the ask_user_question value streamed right
// before the result; both are the settler's, opaque here.
type Settlement struct {
	Key      CallKey
	Kind     SettleKind
	Intent   Intent
	Approved bool
	IsError  bool
	Payload  string
	Display  json.RawMessage
	Status   json.RawMessage
	// Child is the question execution whose result settles the call; the
	// result node that settles it claims that result's delivery.
	Child kernel.ExecID
}

// FailureKind re-exports the stream's failure classification.
type FailureKind = runevent.FailureKind
