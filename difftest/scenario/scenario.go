// Package scenario holds the scripts the differential harness runs against
// both systems and the transcript a run records. A scenario talks to a
// system only through processes, HTTP and SSE.
package scenario

import (
	"context"
	"reflect"

	"github.com/mochyai/difftest/fakeup"
)

// Scenario is one script: the upstream replies per lane and the steps.
type Scenario struct {
	Name     string
	Assets   []string // ids of the old rules and business tests it covers
	Upstream map[string][]fakeup.Reply
	Steps    []Step
	// KnownNewDiff says how the new server is expected to differ until it is consistent.
	KnownNewDiff string
	// KnownNewStop is the step the new server cannot take yet, by its type: the first
	// step of that type in Steps. It is what KnownNewDiff excuses, and only
	// that: the new server must end there as unsupported. Running on, ending elsewhere
	// or completing fails the diff, so the entry is rewritten or removed.
	KnownNewStop Step
	// OldKnownBug names an old behaviour the golden records although it is a
	// known bug (M39); Intended says what the right behaviour is.
	OldKnownBug string
	Intended    string
	// Plan, when set, holds the record to what the script plans, whichever
	// system made it (compare.CheckPlan).
	Plan *Plan
}

// Plan is what a long scenario promises of its record: each lane gets the
// model calls its replies plan, no more and no fewer; each branch's token
// is in what that branch made and in nothing else; every tool call has one
// result. A scenario with a Plan has no spare replies.
type Plan struct{ Branches []Branch }

// Branch is one of the branches that run side by side. Token is text only
// this branch's messages and tool calls carry; Lane is its upstream lane,
// Stream its run stream, History the HTTP step that reads its history.
type Branch struct{ Token, Lane, Stream, History string }

// KnownStop is the index of the step KnownNewStop names, or -1 when it
// names none.
func (s Scenario) KnownStop() int {
	if s.KnownNewStop == nil {
		return -1
	}
	want := reflect.TypeOf(s.KnownNewStop)
	for i, st := range s.Steps {
		if reflect.TypeOf(st) == want {
			return i
		}
	}
	return -1
}

// Env is what a runner gets from the harness.
type Env struct {
	PGAdminDSN string
	WorkDir    string // a fresh directory per run
	Log        func(format string, args ...any)
}

// Runner runs a scenario against one system.
type Runner interface {
	Name() string
	Run(ctx context.Context, s Scenario, env Env) (Transcript, error)
}

// Transcript is everything a run recorded. Probes are kept for the record
// and never compared.
type Transcript struct {
	Scenario string                      `json:"scenario"`
	HTTP     []HTTPFrame                 `json:"http"`
	Steps    []StepFrame                 `json:"steps"`
	Streams  map[string][]SSEFrame       `json:"streams"`
	Upstream map[string][]fakeup.Request `json:"upstream"`
	Probes   map[string][]map[string]any `json:"probes,omitempty"`
	// SideCalls are upstream requests with no lane marker; not compared.
	SideCalls []fakeup.Request `json:"side_calls,omitempty"`
	// Opens is each stream's request path with variables expanded, which
	// the offset invariants read (a resume's requested offset); not compared.
	Opens map[string]string `json:"opens,omitempty"`
}

// HTTPFrame is one request's response, in step order.
type HTTPFrame struct {
	Step   string `json:"step"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	Body   any    `json:"body"`
}

// SSEFrame is one event of a stream. Offset is the SSE id line, kept
// because it is part of the resume contract.
type SSEFrame struct {
	Offset string `json:"offset,omitempty"`
	Event  any    `json:"event"`
}

// StepFrame records the outcome of a step that is not an HTTP response:
// waits, process exits and computer checks.
type StepFrame struct {
	Step   string `json:"step"`
	Result any    `json:"result"`
}
