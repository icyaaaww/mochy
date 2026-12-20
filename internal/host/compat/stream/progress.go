package stream

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"log/slog"
	"slices"
	"sync"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Children reads a sub-agent run's stream: execution's Head and Follow of
// it for the caller.
type Children struct {
	Head   func(ctx context.Context, id kernel.ExecID) (domain.StreamHead, error)
	Follow func(ctx context.Context, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error]
}

// ChildReader is execution's Head and Follow of any stream for a caller.
type ChildReader interface {
	Head(ctx context.Context, p kernel.Principal, id kernel.ExecID) (domain.StreamHead, error)
	Follow(ctx context.Context, p kernel.Principal, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error]
}

// ChildrenOf reads sub-agent streams through x as p sees them.
func ChildrenOf(x ChildReader, p kernel.Principal) Children {
	return Children{
		Head: func(ctx context.Context, id kernel.ExecID) (domain.StreamHead, error) { return x.Head(ctx, p, id) },
		Follow: func(ctx context.Context, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
			return x.Follow(ctx, p, id, cur)
		}}
}

// TransferTools are the tools whose live transfer progress the old
// frontend shows on the call's card.
var TransferTools = []string{toolsdomain.ToolCopy, toolsdomain.ToolCloudPull, toolsdomain.ToolCloudPush}

// Subagents is what the stream of a run reads of the calls it waits for:
// execution's ForegroundCalls of the run with TransferTools (its
// delegations and its foreground transfers), and their streams.
type Subagents struct {
	Children
	Delegations func(ctx context.Context) iter.Seq2[[]execapp.Delegation, error]
	Log         *slog.Logger
}

// roundProgress is the old tool_progress value of a running sub-agent
// (biz.ToolProgress with webmeta.TransferProgress), keys in its order:
// the transfer counts are always 0 for it.
type roundProgress struct {
	ToolCallID string `json:"tool_call_id"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Round      int    `json:"round,omitempty"`
}

// rounds counts the model rounds a run's stream shows ended, as the old
// relay counted them (one RoundEnd per round, written once the round's
// message committed): the closes a commit writes (TEXT_MESSAGE_END,
// TOOL_CALL_END, written only then) end their round; a round mark (Round,
// GenStart) proves every round before it committed. The count never goes
// down, so a reset or a replay from an earlier cursor changes nothing.
type rounds struct{ n int }

func (r *rounds) apply(c domain.Chunk) {
	switch c.Kind {
	case domain.ChunkGenStart, domain.ChunkRound:
		r.n = max(r.n, c.Round-1)
	case domain.ChunkData:
		var ev struct {
			Type runevent.EventType `json:"type"`
			Name string             `json:"name"`
		}
		if json.Unmarshal(c.Payload, &ev) == nil && (ev.Type == runevent.TextMessageEnd || ev.Type == runevent.ToolCallEnd ||
			ev.Type == runevent.Custom && ev.Name == runevent.RoundRemnantName) {
			r.n = max(r.n, c.Round)
		}
	}
}

// roundCursor is where counting a stream with head h starts: the cursor
// before its latest round mark, which proves the rounds before it.
func roundCursor(h domain.StreamHead) kernel.Cursor { return primeCursor(h, h.Tail+1) }

// Rounds is how many model rounds the sub-agent run id ended up to the
// stream's tail when read: the task view's rounds. It reads from the
// latest round mark only.
func (c Children) Rounds(ctx context.Context, id kernel.ExecID) (int, error) {
	h, err := c.Head(ctx, id)
	if err != nil || h.Tail == 0 {
		return 0, err
	}
	var r rounds
	for it, err := range c.Follow(ctx, id, roundCursor(h)) {
		if err != nil {
			return 0, err
		}
		if it.Chunk == nil {
			continue
		}
		r.apply(*it.Chunk)
		if it.Chunk.Seq >= h.Tail {
			break
		}
	}
	return r.n, nil
}

// progress shows a parent stream's running sub-agents' rounds on the call
// that delegated each, as the old relay wrote them into the waiting
// parent's events: one tool_progress per ended round, while the child
// runs in the foreground. A foreground transfer (TransferTools)
// is followed the same way on its own execution's stream, each
// tool_progress it reported shown on its call as the old transfer
// progress: the transfer throttles them where it reports them. It derives them from the child streams, so the
// parent stream holds none and they carry no id: a reconnect shows the
// rounds again from the child stream, and the parent's cursor numbers
// only its own chunks. A call is followed from its TOOL_CALL_START until
// its result is shown, so no progress precedes the call it names. When
// the child leaves the foreground or the result comes, whichever is seen
// first, the follow reads on to the child's tail as it was then: a round
// ended in the foreground is shown even if the follow had not read it.
type progress struct {
	sub    *Subagents
	write  emit
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu sync.Mutex
	// calls are the open Agent calls, each with its follow (nil while its
	// child does not run in the foreground); running is the last set of
	// delegations read, by call. watched: the watch has started.
	calls     map[string]*childFollow
	transfers map[string]bool
	running   map[string]kernel.ExecID
	watched   bool
}

// childFollow follows one child for a call. Once the child left the
// foreground (left), the follow ends at end, the child's tail then
// (-1 until read); at is the seq of the last chunk it read.
type childFollow struct {
	exec     kernel.ExecID
	transfer bool
	cancel   context.CancelFunc
	done     chan struct{}
	left     bool
	end      int64
	at       int64
}

func newProgress(ctx context.Context, sub *Subagents, write emit) *progress {
	if sub == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	return &progress{sub: sub, write: write, ctx: ctx, cancel: cancel, calls: map[string]*childFollow{},
		transfers: map[string]bool{}}
}

// open starts following an Agent call or a transfer; the first starts the
// watch of the run's delegations.
func (p *progress) open(name, call string) {
	transfer := slices.Contains(TransferTools, name)
	if p == nil || name != runapp.AgentTool && !transfer {
		return
	}
	p.mu.Lock()
	if _, ok := p.calls[call]; ok {
		p.mu.Unlock()
		return
	}
	p.calls[call] = nil
	p.transfers[call] = transfer
	if !p.watched {
		p.watched = true
		p.wg.Go(p.watch)
	}
	left := p.match()
	p.mu.Unlock()
	p.finish(left)
}

// settle ends the follow of call before its result is shown: it reads on
// to the child's tail and returns once it stopped, so nothing of call is
// written after.
func (p *progress) settle(call string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	f := p.calls[call]
	transfer := p.transfers[call]
	delete(p.calls, call)
	delete(p.transfers, call)
	var left []*childFollow
	if f != nil && !f.left {
		f.left, left = true, []*childFollow{f}
	}
	p.mu.Unlock()
	if f == nil && transfer {
		// A transfer that ended before the watch read it: its progress is
		// shown from its stream before its result, as the old stream did.
		if f = p.late(call); f != nil {
			left = []*childFollow{f}
		}
	}
	p.finish(left)
	if f != nil {
		<-f.done
	}
}

// late follows call's execution as the run's set reads now, nil when it
// is not there.
func (p *progress) late(call string) *childFollow {
	for ds, err := range p.sub.Delegations(p.ctx) {
		if err != nil {
			p.fail("delegations", err)
			return nil
		}
		for _, d := range ds {
			if d.Call == call {
				ctx, cancel := context.WithCancel(p.ctx)
				f := &childFollow{exec: d.Exec, transfer: true, cancel: cancel, done: make(chan struct{}), end: -1, left: true}
				p.wg.Go(func() { p.follow(ctx, call, f) })
				return f
			}
		}
		return nil
	}
	return nil
}

// stop ends every follow and waits for it: nothing is written after.
func (p *progress) stop() {
	if p == nil {
		return
	}
	p.cancel()
	p.wg.Wait()
}

// watch reads the run's delegations as they change and matches them to
// the open calls.
func (p *progress) watch() {
	for ds, err := range p.sub.Delegations(p.ctx) {
		if err != nil {
			p.fail("delegations", err)
			return
		}
		p.mu.Lock()
		p.running = map[string]kernel.ExecID{}
		for _, d := range ds {
			p.running[d.Call] = d.Exec
		}
		left := p.match()
		p.mu.Unlock()
		p.finish(left)
	}
}

// match follows each open call whose child runs in the foreground and
// returns the follows whose child left it, for finish; a call is followed
// once. Caller holds mu.
func (p *progress) match() (left []*childFollow) {
	for call, f := range p.calls {
		exec, ok := p.running[call]
		switch {
		case f != nil && !f.left && (!ok || f.exec != exec):
			f.left = true
			left = append(left, f)
		case f == nil && ok:
			ctx, cancel := context.WithCancel(p.ctx)
			f := &childFollow{exec: exec, transfer: p.transfers[call], cancel: cancel, done: make(chan struct{}), end: -1}
			p.calls[call] = f
			p.wg.Go(func() { p.follow(ctx, call, f) })
		}
	}
	return left
}

// finish ends each follow of fs at its child's tail as read now, at once
// when it read that far.
func (p *progress) finish(fs []*childFollow) {
	for _, f := range fs {
		h, err := p.sub.Head(p.ctx, f.exec)
		if err != nil {
			p.fail("sub-agent head", err)
			f.cancel()
			continue
		}
		p.mu.Lock()
		f.end = h.Tail
		if f.at >= f.end {
			f.cancel()
		}
		p.mu.Unlock()
	}
}

// follow shows each round f's child ends, from those already ended on,
// through f.end once set.
func (p *progress) follow(ctx context.Context, call string, f *childFollow) {
	defer close(f.done)
	h, err := p.sub.Head(ctx, f.exec)
	if err != nil {
		p.fail("sub-agent head", err)
		return
	}
	var r rounds
	shown := 0
	for it, err := range p.sub.Follow(ctx, f.exec, roundCursor(h)) {
		if err != nil {
			p.fail("sub-agent stream", err)
			return
		}
		if it.Chunk == nil {
			continue
		}
		if f.transfer {
			if v, ok := transferProgress(*it.Chunk); ok && !p.showTransfer(call, v) {
				return
			}
		} else {
			r.apply(*it.Chunk)
			for ; shown < r.n; shown++ {
				if !p.show(call, shown+1) {
					return
				}
			}
		}
		p.mu.Lock()
		f.at = it.Chunk.Seq
		ended := f.end >= 0 && f.at >= f.end
		p.mu.Unlock()
		if ended {
			return
		}
	}
}

// show writes round of call.
func (p *progress) show(call string, round int) bool {
	ev, err := runevent.NewCustom(toolProgressName, roundProgress{ToolCallID: call, Round: round})
	if err != nil {
		p.fail("tool_progress", err)
		return false
	}
	return p.write(noID, ev) == nil
}

// transferProgress is the progress a chunk of a transfer's stream reports.
func transferProgress(c domain.Chunk) (tool.Progress, bool) {
	if c.Kind != domain.ChunkData {
		return tool.Progress{}, false
	}
	var ev runevent.Event
	if json.Unmarshal(c.Payload, &ev) != nil || ev.Type != runevent.Custom || ev.Name != toolProgressName {
		return tool.Progress{}, false
	}
	var v tool.Progress
	if json.Unmarshal(ev.Value, &v) != nil {
		return tool.Progress{}, false
	}
	return v, true
}

// showTransfer writes a transfer's progress v on call, in the old shape.
func (p *progress) showTransfer(call string, v tool.Progress) bool {
	ev, err := runevent.NewCustom(toolProgressName, roundProgress{ToolCallID: call, Done: v.Done, Total: v.Total,
		Bytes: v.Bytes, TotalBytes: v.TotalBytes})
	if err != nil {
		p.fail("tool_progress", err)
		return false
	}
	return p.write(noID, ev) == nil
}

// fail logs a read that stopped the progress of a call; the stream goes
// on without it. A cancelled follow is no failure.
func (p *progress) fail(what string, err error) {
	if p.ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	p.sub.Log.WarnContext(p.ctx, "compat/stream: sub-agent progress stopped", "read", what, "err", err)
}
