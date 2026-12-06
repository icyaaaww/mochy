package domain

import "encoding/json"

// TodoState is a branch's todo list as its history leaves it. It is never
// stored on its own: the list is the value of the latest successful
// TodoWrite, and each counter counts the assistant turns after that write
// or after the latest todo reminder (all turns when there is none).
type TodoState struct {
	Items              []TodoItem
	TurnsSinceWrite    int
	TurnsSinceReminder int
	// RemindedSinceWrite is true when a full todo reminder has already been
	// shown in the current Compaction Segment since the latest TodoWrite.
	RemindedSinceWrite bool
}

// TodoReminderTurnTrigger is how many assistant turns must pass both since
// the last write and since the last reminder before the next reminder.
const TodoReminderTurnTrigger = 10

// TodoReminderDue reports whether s calls for a reminder. Whether the agent
// has TodoWrite at all is the caller's to check.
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

// Result records the result of call id. Only a successful TodoWrite whose
// arguments parse and validate writes; a result settles its call either way,
// so it is never matched to a later call with the same id.
func (f *TodoFold) Result(id string, failed bool) {
	c, ok := f.pending[id]
	if !ok {
		return
	}
	delete(f.pending, id)
	if failed || c.Name != ToolTodoWrite || c.pos.before(f.wrote) {
		return
	}
	var a TodoArgs
	if json.Unmarshal([]byte(c.Args), &a) != nil || ValidateTodos(a.Todos) != nil {
		return
	}
	next := normalize(a.Todos)
	if !sameOpenTodos(f.items, next) {
		f.remindedSinceWrite = false
	}
	f.items, f.wrote = next, c.pos
}

// sameOpenTodos reports whether a and b have the same non-completed items
// (Content and Status in order), ignoring completed items and UI-only activeForm.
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
