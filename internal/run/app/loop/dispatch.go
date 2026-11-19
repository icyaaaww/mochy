package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"maps"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// ordinary lists the keys whose calls run as executions: known tools that
// do not park.
func (a *attempt) ordinary(keys []domain.CallKey) []ExecStart {
	var starts []ExecStart
	for _, k := range keys {
		c := a.calls[k]
		if t, known := a.box.Traits[c.Name]; known && domain.TraitsOf(t).Defers == "" {
			starts = append(starts, ExecStart{Key: k, Exec: a.exec(k), Name: c.Name, Call: c.WireID})
		}
	}
	return starts
}

// prepare resolves the world once for the ordinary calls among keys and
// takes their executions, then queues the calls that may ask. A mount
// awaiting approval marks those that need the environment awaiting instead
// (D-al-22); the others run without one. Caller holds mu.
func (a *attempt) prepare(ctx context.Context, keys []domain.CallKey) error {
	if err := a.resolve(ctx, keys); err != nil {
		return err
	}
	a.queueAsks(keys)
	return nil
}

// resolve is prepare's world and executions. Caller holds mu.
func (a *attempt) resolve(ctx context.Context, keys []domain.CallKey) error {
	starts := a.ordinary(keys)
	if len(starts) == 0 {
		return nil
	}
	w, await, err := resolveWorld(ctx, a.d.p.Worlds, a.spec.Branch)
	if err != nil {
		return fmt.Errorf("resolve world: %w", err)
	}
	a.world = w
	var run []ExecStart
	for _, s := range starts {
		if await != nil && a.box.Traits[s.Name].Needs.World {
			a.awaiting[s.Key] = await
			continue
		}
		delete(a.awaiting, s.Key)
		run = append(run, s)
	}
	return a.adopt(ctx, run)
}

// turn is one asking call's place in its batch: it may ask once after is
// closed, and closes done when it has recorded how it ended.
type turn struct{ after, done chan struct{} }

// queueAsks gives the calls among keys that may ask a turn each, in call
// order: eino runs a batch's calls on goroutines of their own, and each
// asks after the one before it was recorded, so it reads what that one
// asked (inbox's AskIn shares or holds back an approval) and the user is asked in the order the model
// called. Caller holds mu.
func (a *attempt) queueAsks(keys []domain.CallKey) {
	prev := make(chan struct{})
	close(prev)
	for _, k := range keys {
		if a.mayAsk(k) {
			t := turn{after: prev, done: make(chan struct{})}
			a.turns[k], prev = t, t.done
		}
	}
}

// waitTurn waits for call k's turn, if it has one, and returns what ends
// it. Each turn is taken once.
func (a *attempt) waitTurn(k domain.CallKey) (end func()) {
	a.mu.Lock()
	t, ok := a.turns[k]
	delete(a.turns, k)
	a.mu.Unlock()
	if !ok {
		return func() {}
	}
	<-t.after
	return func() { close(t.done) }
}

// mayAsk reports whether call k may ask the user: a question tool, or a
// call waiting for an approval. Caller holds mu.
func (a *attempt) mayAsk(k domain.CallKey) bool {
	_, awaiting := a.awaiting[k]
	return awaiting || a.traits(a.calls[k].Name).Defers == tool.DeferQuestion
}

// resolveWorld is b's world; a branch with no focus has none, and a mount
// awaiting approval gives the approval to ask.
func resolveWorld(ctx context.Context, r WorldResolver, b kernel.BranchID) (w execenv.World, await *envapp.ErrAwaitingApproval, err error) {
	w, err = r.Do(ctx, b)
	switch {
	case errors.Is(err, envdomain.ErrNoFocus):
		return nil, nil, nil
	case errors.As(err, &await):
		return nil, await, nil
	}
	return w, nil, err
}

// adopt takes the executions of starts. Caller holds mu.
func (a *attempt) adopt(ctx context.Context, starts []ExecStart) error {
	if len(starts) == 0 {
		return nil
	}
	leases, err := a.d.w.AdoptExecs(ctx, a.write(), starts)
	if err != nil {
		return fmt.Errorf("adopt execs: %w", err)
	}
	maps.Copy(a.execLeases, leases)
	return nil
}

// resultWrite is the result of call k: ending its execution when the
// attempt holds one, and delivering the granted approval it resumed from,
// so that approval stops holding (inbox's AskIn). However that call ends,
// its result carries the approval's settled card and streams its status
// first. Caller holds mu.
func (a *attempt) resultWrite(k domain.CallKey, text string, isError bool, spill *tool.SpillRef) ResultWrite {
	c := a.calls[k]
	n := ResultNode(a.d.newNode(), a.spec.Run, c.WireID, c.Name, text, isError)
	setResult(&n, func(r *wire.ToolResult) { r.Spill = spill })
	s := a.resumed[k]
	n.Display = s.Display
	w := ResultWrite{Key: k, Exec: a.exec(k), WireID: c.WireID, Node: &n, Delivers: s.Child, Status: s.Status}
	if l, ok := a.execLeases[w.Exec]; ok {
		w.Effect, w.ExecLease = EffectEnd, l
	}
	return w
}

// record commits results one Tx at a time and shows them only after.
func (a *attempt) record(ctx context.Context, rs ...ResultWrite) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	head, err := a.d.w.RecordResults(ctx, a.write(), rs)
	if err != nil {
		return fmt.Errorf("record results: %w", err)
	}
	a.head = head
	for _, r := range rs {
		if r.Effect == EffectEnd || r.Effect == EffectBackground {
			delete(a.execLeases, r.Exec)
		}
		if r.Effect == EffectAsk {
			a.dispatched[r.Key] = true
		}
		if r.Node == nil {
			continue
		}
		if err := a.apply(*r.Node, nil); err != nil {
			return err
		}
		a.emitMetadata(*r.Node)
	}
	return nil
}

// emitMetadata streams a tool result's display-only metadata after its
// TOOL_CALL_RESULT, the old tool_result_metadata (code:inbox#23), with the
// result's images; a result with neither has none. Caller holds mu.
func (a *attempt) emitMetadata(n wire.Node) {
	images := shownImages(n)
	if len(n.Display) == 0 && len(images) == 0 {
		return
	}
	var m agui.ToolResultMetadata
	if len(n.Display) > 0 {
		if err := json.Unmarshal(n.Display, &m); err != nil {
			a.d.log.Warn("tool result display not an object; metadata not sent", "run", a.spec.Run, "err", err)
			return
		}
	}
	res, _ := n.Result()
	m.ToolCallID = res.CallID
	ev, err := agui.NewCustom(agui.ToolResultMetadataName, withImages(m, images))
	if err != nil {
		a.d.log.Warn("tool_result_metadata not encodable; not sent", "run", a.spec.Run, "err", err)
		return
	}
	a.emit(ev)
}

// backgroundDisplay is display d of a receipt that names task exec, with
// background_task added, as every old receipt carried it; a d that is not
// an object stays as it is (emitMetadata reports it).
func backgroundDisplay(d json.RawMessage, exec kernel.ExecID) json.RawMessage {
	// Strings only: the marshal cannot fail.
	task, _ := json.Marshal(map[string]agui.BackgroundTask{"background_task": {TaskID: string(exec), Status: agui.TaskRunning}})
	return mergeDisplay(d, task)
}

// mergeDisplay is display d with the keys of extra added over it, as a
// granted approval's card joins what the call it resumed wrote; a d that
// is not an object stays as it is (emitMetadata reports it), and an extra
// that is not one adds nothing.
func mergeDisplay(d, extra json.RawMessage) json.RawMessage {
	m := map[string]json.RawMessage{}
	if len(d) > 0 && json.Unmarshal(d, &m) != nil {
		return d
	}
	add := map[string]json.RawMessage{}
	if json.Unmarshal(extra, &add) != nil {
		return d
	}
	maps.Copy(m, add)
	// Raw values that already decoded: marshalling them cannot fail.
	out, _ := json.Marshal(m)
	return out
}

// settledWrite is the result of a call its settlement closed: the
// settler's display (a question's card) on the node and its status event
// before the result. A denied approval closes its call the same way.
// Caller holds mu.
func (a *attempt) settledWrite(act domain.Action, text string, isError bool) ResultWrite {
	w := a.resultWrite(act.Key, text, isError, nil)
	if act.Kind == domain.ActSettled || act.Kind == domain.ActDenied {
		w.Node.Display, w.Status = act.Settle.Display, act.Settle.Status
	}
	w.Delivers = act.Settle.Child
	return w
}

// closedQuestion is the display and status of a question the user's stop
// closed: a cancelled card, as the inbox settles it.
func closedQuestion(wire string) (display, status json.RawMessage) {
	display, _ = json.Marshal(map[string]map[string]string{agui.AskUserQuestionName: {"status": agui.QuestionCancelled}})
	status, _ = json.Marshal(agui.AskUserQuestion{ToolCallID: wire, Status: agui.QuestionCancelled})
	return display, status // fixed shapes, always marshal
}

func textOf(r *schema.ToolResult) string {
	if r == nil {
		return ""
	}
	var s string
	for _, p := range r.Parts {
		if p.Type == schema.ToolPartTypeText {
			s += p.Text
		}
	}
	return s
}

type noEmit struct{}

func (noEmit) Progress(kernel.ExecID, tool.Progress) error { return nil }
func (noEmit) Output(kernel.ExecID, []byte) error          { return nil }
