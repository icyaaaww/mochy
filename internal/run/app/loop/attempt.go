package loop

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/agui"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// callInfo is what dispatching a committed call needs.
type callInfo struct {
	Name, Args, WireID string
}

// node is a committed node as the attempt holds it: the wire node the
// view folds, and Msg, the message the model is shown for it.
type node struct {
	wire.Node
	Msg *schema.Message
}

// attempt is the in-memory state of one Drive. History is read once; after
// that the attempt applies its own commits, and ExpectedSeq catches any
// drift (D-alapp-5). mu serialises every commit and the state it changes,
// so results of parallel calls are recorded one at a time (D-al-7).
type attempt struct {
	d    *Driver
	spec AttemptSpec
	in   DriveInput
	box  Toolbox

	// system are the instructors' instructions, fixed for the attempt.
	system []string

	mu         sync.Mutex
	ref        domain.AttemptRef
	nodes      []node
	view       domain.AttemptView
	head       kernel.Seq
	cursor     kernel.Cursor
	segment    *convdomain.SegmentView
	calls      map[domain.CallKey]callInfo
	byWire     map[string]domain.CallKey
	dispatched map[domain.CallKey]bool
	awaiting   map[domain.CallKey]*envapp.ErrAwaitingApproval
	// turns are the turns of the dispatched calls that may ask the user
	// (queueAsks).
	turns map[domain.CallKey]turn
	// resumed is the settled approval each call takeover runs again
	// resumes from: that call's result delivers its question execution
	// and carries its settled card.
	resumed    map[domain.CallKey]domain.Settlement
	execLeases map[kernel.ExecID]kernel.LeaseRef
	delegs     []tool.Deferred
	world      execenv.World
	lastStop   domain.StopReason
	lastFinish string
	// emptyTurn: the last response held nothing and was not committed.
	emptyTurn bool
	// injected: the injectors were consulted for the run's first boundary;
	// lead is what they gave, kept until a claim commits it.
	injected bool
	lead     []wire.Node
	// lastRound is the run's last committed assistant node.
	lastRound     kernel.NodeID
	lastContentAt int64
	// overflow is the last request refused as too long, until a
	// compaction answers it.
	overflow *domain.Overflow
	// sendNow is the tool batch in progress, nil outside one: a send-now
	// closes it (Batches).
	sendNow <-chan struct{}

	// round is the open model call; got its chunks so far, partial their
	// text.
	round   *domain.Round
	stream  streamState
	partial string
	got     []*schema.Message
}

func (d *Driver) newAttempt(in DriveInput, box Toolbox) *attempt {
	return &attempt{d: d, spec: in.Spec, in: in, box: box,
		view:       domain.AttemptView{Run: in.Spec.Run},
		calls:      map[domain.CallKey]callInfo{},
		byWire:     map[string]domain.CallKey{},
		dispatched: map[domain.CallKey]bool{},
		awaiting:   map[domain.CallKey]*envapp.ErrAwaitingApproval{},
		turns:      map[domain.CallKey]turn{},
		resumed:    map[domain.CallKey]domain.Settlement{},
		execLeases: map[kernel.ExecID]kernel.LeaseRef{},
	}
}

// apply folds a committed node into the attempt. shown is the reply the
// model gave, for the round's own assistant node; nil for every other
// node, whose message is converted from n, as a later attempt reading it
// from history converts it. Caller holds mu, or owns the attempt alone.
func (a *attempt) apply(n wire.Node, shown *schema.Message) error {
	if shown == nil {
		m, err := msg.FromWire(a.d.registry, n)
		if err != nil {
			return err
		}
		shown = m.Msg
	}
	v, err := a.view.Apply(n)
	if err != nil {
		return err
	}
	a.view, a.emptyTurn = v, false
	a.nodes = append(a.nodes, node{Node: n, Msg: shown})
	if n.Role == wire.RoleAssistant {
		if n.Origin.Run == a.spec.Run {
			a.lastRound = n.ID
		}
		if n.Superseded {
			return nil
		}
		for i, c := range shown.ToolCalls {
			key := domain.CallKey{Node: n.ID, Ordinal: i}
			a.calls[key] = callInfo{Name: c.Function.Name, Args: c.Function.Arguments, WireID: c.ID}
			a.byWire[c.ID] = key
		}
	}
	return nil
}

func (a *attempt) write() Write {
	return Write{Ref: a.ref, Owner: a.spec.Owner, Tree: a.spec.Tree, Branch: a.spec.Branch,
		Exec: a.spec.Exec, RootRun: a.spec.RootRun, RootBranch: a.spec.RootBranch, AdmitKey: a.spec.AdmitKey,
		Expected: a.head, StreamUpTo: a.cursor, Model: a.spec.Config.Model}
}

// emit shows ev on the attempt's stream. Caller holds mu.
func (a *attempt) emit(ev ...agui.Event) {
	for _, e := range ev {
		if substantive(e) {
			e.ContentAt = a.d.clock.Now().UnixMilli()
			e.PreviousContentAt = a.lastContentAt
			a.lastContentAt = e.ContentAt
			recordContent(&a.stream.timing, e)
		}
		a.cursor = a.d.w.Emit(a.ref, e)
	}
}

func (a *attempt) traits(name string) domain.ToolTraits {
	return domain.TraitsOf(a.box.Traits[name])
}

func (a *attempt) exec(k domain.CallKey) kernel.ExecID { return domain.ExecOf(a.spec.Run, k) }

// messages is what the model sees: the system instructions, then the
// context planned over committed nodes only (code:execution#33), so an
// attempt rebuilt from the store sends what this one would have. Caller
// holds mu.
func (a *attempt) messages() []*schema.Message { return a.messagesUpTo(len(a.nodes)) }

// messagesUpTo is messages over the first n committed nodes: a summary
// request shows the model what the request it summarizes would have up to
// its cut. Caller holds mu.
func (a *attempt) messagesUpTo(n int) []*schema.Message {
	c := a.context(n)
	var out []*schema.Message
	if s := a.spec.Config.Instructions; s != "" {
		out = append(out, schema.SystemMessage(s))
	}
	for _, s := range a.system {
		out = append(out, schema.SystemMessage(s))
	}
	out = append(out, a.render(c.Lead)...)
	if c.Segment != nil {
		out = append(out, schema.UserMessage(domain.Handoff(c.Segment.Summary)))
	}
	return append(out, a.render(c.Body)...)
}

func (a *attempt) render(ss []domain.Shown) []*schema.Message {
	out := make([]*schema.Message, 0, len(ss))
	for _, s := range ss {
		m := a.nodes[s.Index].Msg
		switch s.Kind {
		case domain.ShowText:
			m = &schema.Message{Role: schema.Assistant, Content: m.Content, Name: m.Name}
		case domain.ShowAborted:
			c := m.ToolCalls[s.Call]
			m = schema.ToolMessage(domain.TextAborted, c.ID, schema.WithToolName(c.Function.Name))
		}
		out = append(out, m)
	}
	return out
}

// context plans the request over the first n committed nodes. Caller
// holds mu.
func (a *attempt) context(n int) domain.ModelContext {
	return domain.PlanModel(a.path(n), a.segment, a.spec.Run)
}

// path is the plan's view of the first n committed nodes. Caller holds mu.
func (a *attempt) path(n int) []domain.PlanNode {
	path := make([]domain.PlanNode, n)
	for i, node := range a.nodes[:n] {
		path[i] = planNode(node)
	}
	return path
}

// planNode is n as the plan reads it. HasText is that of the message the
// model is shown: a reply whose text is one of several parts shows none
// as Content.
func planNode(n node) domain.PlanNode {
	p := domain.PlanNode{ID: n.ID, Role: n.Role, Run: n.Origin.Run, Incomplete: n.Incomplete, Superseded: n.Superseded,
		Notices: len(n.Notices) > 0, HasText: strings.TrimSpace(n.Msg.Content) != "", Answers: n.Msg.ToolCallID}
	for _, c := range n.Msg.ToolCalls {
		p.Calls = append(p.Calls, c.ID)
	}
	return p
}

// load reads the branch path once and folds its nodes.
func (a *attempt) load(ctx context.Context) error {
	h, err := a.d.p.History.ReadMessages(ctx, a.spec.Branch)
	if err != nil {
		return fmt.Errorf("read history: %w", err)
	}
	for _, n := range h.View.Nodes {
		if err := a.apply(n.Node, nil); err != nil {
			return fmt.Errorf("fold history: %w", err)
		}
	}
	a.head, a.segment = h.View.Head, h.Segment
	return nil
}
