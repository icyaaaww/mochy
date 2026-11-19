package loop

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
)

// TextUnknownTool is the result of a call to a tool the selection lacks.
const TextUnknownTool = "There is no tool with this name."

// TextBackground is the receipt of a call that went to the background
// without one of its own.
const TextBackground = "The tool call continues in the background; its result will arrive later."

// runCall dispatches committed call k and records how it ended. It returns
// the text eino hands the model's state; the next boundary rebuilds the
// messages from history, so a parked call's empty text is never sent.
func (a *attempt) runCall(ctx context.Context, k domain.CallKey) (string, error) {
	a.mu.Lock()
	c, ok := a.calls[k]
	await, awaiting := a.awaiting[k]
	exec := a.exec(k)
	lease, held := a.execLeases[exec]
	world, sendNow := a.world, a.sendNow
	a.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("%w: %v", domain.ErrUnknownToolCall, k)
	}
	if _, known := a.box.Traits[c.Name]; !known {
		a.mu.Lock()
		w := a.resultWrite(k, TextUnknownTool, true, nil)
		a.mu.Unlock()
		return TextUnknownTool, a.record(ctx, w)
	}
	defer a.waitTurn(k)()
	if awaiting {
		d, err := inboxapp.QuestionDeferred(exec, k.Pos(), await.Intent())
		if err != nil {
			return "", err
		}
		return "", a.record(ctx, ResultWrite{Key: k, Exec: exec, WireID: c.WireID, Effect: EffectAsk, Deferred: &d})
	}
	sc := toolrt.Scope{Owner: a.spec.Owner, Run: a.spec.Run, RootRun: a.spec.RootRun, RunExec: a.spec.Exec, Branch: a.spec.Branch,
		Tree: a.spec.Tree, Exec: exec, Pos: k.Pos(), Call: c.WireID, Selection: a.spec.Config.Selection, World: envapp.CallWorld(world), Emit: noEmit{},
		Files: a.files()}
	// The exec key is not renewed (D-r2-1): it follows this process's
	// liveness row, and ctx, derived from the attempt's Hold, ends the call
	// when the process stops itself.
	if held {
		sc.Lease, sc.Emit, sc.YieldNow, sc.Drain = &lease, a.d.p.Execs.Emitter(lease, exec), sendNow, a.in.Drain
	}
	o, err := a.invokeTool(ctx, toolrt.Invocation{Scope: sc, Name: c.Name, Args: c.Args})
	if err != nil {
		return "", fmt.Errorf("tool %s: %w", c.Name, err)
	}
	act, err := domain.ClassifyDispatch(k, a.traits(c.Name), domain.DispatchOutcome{IsError: o.IsError, Spill: o.Spill, Deferred: o.Deferred})
	if err != nil {
		return "", err
	}
	// A stopped call's result, its output so far, arrives on a cancelled
	// ctx; it is recorded on a detached one, still fenced by the lease.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	media, err := a.resultMedia(sctx, string(exec), o.Result)
	var text string
	if err == nil {
		text, err = a.settle(sctx, act, o, media)
	}
	if o.Release != nil && final(err) {
		o.Release(sctx)
	}
	if err == nil {
		return text, nil
	}
	if o.Deferred != nil && o.Deferred.Kind == tool.DeferBackground {
		a.d.p.Tools.AbortDetached(exec)
	}
	return "", err
}

// final reports whether a call whose result record ended with err is never
// dispatched again: its result committed, or the run's stop or the
// branch's deletion refused it. Any other failure leaves the call to the
// next attempt, which reattaches to its process.
func final(err error) bool {
	return err == nil || errors.Is(err, execdomain.ErrStopped) || errors.Is(err, ErrBranchDeleted)
}

// invokeTool runs the call. A panic in tool code ends only this call, with
// an error result; the process and the calls beside it go on.
func (a *attempt) invokeTool(ctx context.Context, inv toolrt.Invocation) (o toolrt.Outcome, err error) {
	defer func() {
		if r := recover(); r != nil {
			a.d.log.ErrorContext(ctx, "tool panic", "run", a.spec.Run, "tool", inv.Name, "exec", inv.Exec,
				"panic", r, "stack", string(debug.Stack()))
			o, err = toolrt.ErrorOutcome(fmt.Errorf("tool %s panicked: %v", inv.Name, r)), nil
		}
	}()
	return a.d.exec(ctx, inv)
}

// files is the read witness as of now, so a call sees the results this
// round recorded before it started.
func (a *attempt) files() *tool.FileContext {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.fileContext()
}

// settle records what a dispatched call ended with, o. The file state the
// call observed, its display metadata, its external sources and media,
// the result's stored images, are persisted on its result node; the
// read of a command it made commits with it, and its events are shown
// right before its result.
func (a *attempt) settle(ctx context.Context, act domain.Action, o toolrt.Outcome, media wire.Parts) (string, error) {
	text := textOf(o.Result)
	switch act.Kind {
	case domain.ActAsk:
		a.mu.Lock()
		wire := a.calls[act.Key].WireID
		a.mu.Unlock()
		return "", a.record(ctx, ResultWrite{Key: act.Key, Exec: a.exec(act.Key), WireID: wire, Effect: EffectAsk,
			Deferred: act.Deferred})
	case domain.ActDelegate:
		a.mu.Lock()
		a.dispatched[act.Key] = true
		a.delegs = append(a.delegs, *act.Deferred)
		a.mu.Unlock()
		return "", nil
	case domain.ActBackground:
		if text == "" {
			text = TextBackground
		}
	}
	a.mu.Lock()
	w := a.resultWrite(act.Key, text, act.Outcome.IsError, act.Outcome.Spill)
	setResult(w.Node, func(r *wire.ToolResult) { r.File = o.File })
	w.Node.Display = mergeDisplay(o.Display, w.Node.Display)
	if act.Kind == domain.ActBackground {
		w.Effect, w.Deferred = EffectBackground, act.Deferred
		w.Node.Display = backgroundDisplay(w.Node.Display, act.Deferred.Exec)
	}
	w.Node.Annotations.Sources = o.Sources
	w.Node.Parts = append(w.Node.Parts, media...)
	w.End = toolsapp.CallOutcome(o)
	w.Events = o.Events
	w.Read = o.Read
	a.mu.Unlock()
	return text, a.record(ctx, w)
}
