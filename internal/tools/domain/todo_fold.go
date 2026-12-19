package domain

import (
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// TodoState is a branch's todo list as its history leaves it. It is never
// stored on its own: the list is folded from every successful update_plan call,
// and each counter counts the assistant turns after the latest successful write
// or after the latest todo reminder (all turns when there is none).
type TodoState struct {
	Items              []TodoItem
	TurnsSinceWrite    int
	TurnsSinceReminder int
	// RemindedSinceWrite is true when a full todo reminder has already been
	// shown in the current Compaction Segment since the latest update_plan.
	RemindedSinceWrite bool
}

// TodoReminderTurnTrigger is how many assistant turns must pass both since
// the last write and since the last reminder before the next reminder.
const TodoReminderTurnTrigger = 10

// TodoReminderDue reports whether s calls for a reminder. Whether the agent
// has update_plan at all is the caller's to check.
func TodoReminderDue(s TodoState) bool {
	return !AllTodosCompleted(s.Items) &&
		s.TurnsSinceWrite >= TodoReminderTurnTrigger &&
		s.TurnsSinceReminder >= TodoReminderTurnTrigger
}

// TodoCall is one tool call of an assistant turn.
type TodoCall struct {
	ID, Name, Args string
}

// TodoFold folds a branch's history, oldest node first, into a TodoState.
// The zero value is an empty history.
type TodoFold struct {
	turns              int
	pending            map[string]pendingCall // call id -> the latest call awaiting its result
	writes             []settledWrite         // non-failed update_plan calls ordered by callPos
	items              []TodoItem
	wrote              callPos // position of the latest successful write; zero for none
	reminded           int     // turns at the latest reminder; zero is the same as none
	remindedSinceWrite bool    // a full reminder appeared in the current segment after wrote
}

// callPos orders calls: by turn (from 1), then by index within the turn.
type callPos struct{ turn, index int }

func (p callPos) before(q callPos) bool {
	return p.turn < q.turn || p.turn == q.turn && p.index < q.index
}

type pendingCall struct {
	TodoCall
	pos callPos
}

type settledWrite struct {
	pos  callPos
	args string
}

// Assistant records an assistant turn and the calls it made. A later call
// with an id already awaiting a result takes that id over.
func (f *TodoFold) Assistant(calls []TodoCall) {
	f.turns++
	for i, c := range calls {
		if c.ID == "" {
			continue
		}
		if f.pending == nil {
			f.pending = map[string]pendingCall{}
		}
		f.pending[c.ID] = pendingCall{c, callPos{f.turns, i}}
	}
}

// Result records the result of call id. Only a successful update_plan whose
// arguments apply cleanly updates the list; a result settles its call either
// way, so it is never matched to a later call with the same id.
//
// In the common monotonic case (results arriving in call order) this runs in
// O(1). If an earlier update_plan's result arrives after a later one, settled
// writes are replayed in callPos order so incremental updates fold identically.
func (f *TodoFold) Result(id string, failed bool) {
	c, ok := f.pending[id]
	if !ok {
		return
	}
	delete(f.pending, id)
	if failed || !isPlanCall(c.Name) {
		return
	}
	w := settledWrite{pos: c.pos, args: c.Args}
	if len(f.writes) == 0 || f.writes[len(f.writes)-1].pos.before(c.pos) {
		f.writes = append(f.writes, w)
		tr, err := ApplyTodoJSON(f.items, c.Args)
		if err != nil {
			return
		}
		if !sameOpenTodos(f.items, tr.Open) {
			f.remindedSinceWrite = false
		}
		f.items, f.wrote = tr.Open, c.pos
		return
	}
	idx := len(f.writes)
	for idx > 0 && c.pos.before(f.writes[idx-1].pos) {
		idx--
	}
	f.writes = slices.Insert(f.writes, idx, w)
	f.replayWrites()
}

func (f *TodoFold) replayWrites() {
	prevOpen := f.items
	var items []TodoItem
	var wrote callPos
	for _, w := range f.writes {
		tr, err := ApplyTodoJSON(items, w.args)
		if err != nil {
			continue
		}
		items, wrote = tr.Open, w.pos
	}
	if !sameOpenTodos(prevOpen, items) {
		f.remindedSinceWrite = false
	}
	f.items, f.wrote = items, wrote
}

// sameOpenTodos reports whether a and b have the same non-completed items
// (Content and Status in order), ignoring completed items.
func sameOpenTodos(a, b []TodoItem) bool {
	i, j := 0, 0
	for {
		for i < len(a) && a[i].Status == TodoCompleted {
			i++
		}
		for j < len(b) && b[j].Status == TodoCompleted {
			j++
		}
		if i == len(a) || j == len(b) {
			return i == len(a) && j == len(b)
		}
		if a[i].Content != b[j].Content || a[i].Status != b[j].Status {
			return false
		}
		i++
		j++
	}
}

// Reminder records a full todo reminder node (listing open items).
func (f *TodoFold) Reminder() {
	f.reminded, f.remindedSinceWrite = f.turns, true
}

// ShortReminder records a single-line unchanged todo reminder node: it resets
// TurnsSinceReminder without marking the item list as visible in this segment.
func (f *TodoFold) ShortReminder() {
	f.reminded = f.turns
}

// Compact records a compaction boundary: earlier reminders are no longer
// visible verbatim, so the next due reminder lists open items again.
func (f *TodoFold) Compact() {
	f.remindedSinceWrite = false
}

// State returns the folded state; its items are a copy. A write's own
// turn does not count against it.
func (f *TodoFold) State() TodoState {
	return TodoState{
		Items:              append([]TodoItem{}, f.items...),
		TurnsSinceWrite:    f.turns - f.wrote.turn,
		TurnsSinceReminder: f.turns - f.reminded,
		RemindedSinceWrite: f.remindedSinceWrite,
	}
}

// FoldTodoEntries folds a branch's timeline entries into a TodoState. If an
// active compaction segment boundary ref is provided, reaching it records a
// compaction boundary on the fold.
func FoldTodoEntries(entries []wire.PathEntry, segmentUpTo ...wire.NodeRef) TodoState {
	var segUpTo wire.NodeRef
	if len(segmentUpTo) > 0 {
		segUpTo = segmentUpTo[0]
	}
	var f TodoFold
	for _, e := range entries {
		switch ent := e.Entry.(type) {
		case wire.Segment:
			f.Compact()
		case wire.Node:
			if !ent.Superseded {
				switch ent.Role {
				case wire.RoleInjection:
					if !wire.IsContextEntry(ent) {
						txt := soleText(ent.Parts)
						switch {
						case IsFullTodoReminderText(txt):
							f.Reminder()
						case IsTodoReminderText(txt):
							f.ShortReminder()
						}
					}
				case wire.RoleAssistant:
					var calls []TodoCall
					for _, p := range ent.Parts {
						if c, ok := p.(wire.ToolCall); ok {
							calls = append(calls, TodoCall{ID: c.CallID, Name: c.Name, Args: c.Args})
						}
					}
					f.Assistant(calls)
				case wire.RoleTool:
					if r, ok := ent.Result(); ok {
						f.Result(r.CallID, isFailedToolResult(r))
					}
				}
			}
		}
		if segUpTo != (wire.NodeRef{}) && e.Ref == segUpTo {
			f.Compact()
		}
	}
	return f.State()
}

// FoldTimelineTodos returns the branch's current open todo list folded from
// entries.
func FoldTimelineTodos(entries []wire.PathEntry) []TodoItem {
	return FoldTodoEntries(entries).Items
}

// FoldTodosBefore returns the branch's open todo list immediately before the
// ordinal-th tool call (0-based among ToolCall parts) of assistant node runs.
// Committed turns before node are folded normally; earlier update_plan calls in
// node itself are applied in ordinal order unless their committed tool result
// in entries[roundIdx+1:] failed.
func FoldTodosBefore(entries []wire.PathEntry, node kernel.NodeID, ordinal int) []TodoItem {
	roundIdx := -1
	var roundNode wire.Node
	for i, e := range entries {
		if n, ok := e.Entry.(wire.Node); ok && !n.Superseded && n.Role == wire.RoleAssistant && n.ID == node {
			roundIdx = i
			roundNode = n
			break
		}
	}
	if roundIdx < 0 {
		return FoldTimelineTodos(entries)
	}
	cur := FoldTimelineTodos(entries[:roundIdx])
	var committedFailed map[string]bool
	for _, e := range entries[roundIdx+1:] {
		n, ok := e.Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleTool {
			continue
		}
		if r, ok := n.Result(); ok && r.CallID != "" {
			if committedFailed == nil {
				committedFailed = map[string]bool{}
			}
			committedFailed[r.CallID] = isFailedToolResult(r)
		}
	}
	seen := 0
	for _, p := range roundNode.Parts {
		c, ok := p.(wire.ToolCall)
		if !ok {
			continue
		}
		if seen >= ordinal {
			break
		}
		seen++
		if !isPlanCall(c.Name) || (c.CallID != "" && committedFailed[c.CallID]) {
			continue
		}
		if tr, err := ApplyTodoJSON(cur, c.Args); err == nil {
			cur = tr.Open
		}
	}
	return cur
}

func isFailedToolResult(r wire.ToolResult) bool {
	return r.Status != wire.ToolOK || IsToolErrorResult(r.Content)
}

// soleText is the text of content that is one text part, else "".
func soleText(ps wire.Parts) string {
	if len(ps) != 1 {
		return ""
	}
	t, _ := ps[0].(wire.Text)
	return t.Text
}
