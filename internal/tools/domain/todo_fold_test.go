package domain

import "testing"

// step is one history node as the fold sees it.
type step func(*TodoFold)

func write(id, content string, s TodoStatus) step {
	args := `{"todos":[{"content":"` + content + `","activeForm":"Working","status":"` + string(s) + `"}]}`
	return func(f *TodoFold) { f.Assistant([]TodoCall{{ID: id, Name: ToolTodoWrite, Args: args}}) }
}

func call(id, name, args string) step {
	return func(f *TodoFold) { f.Assistant([]TodoCall{{ID: id, Name: name, Args: args}}) }
}

func result(id string, failed bool) step { return func(f *TodoFold) { f.Result(id, failed) } }

func turn() step     { return func(f *TodoFold) { f.Assistant(nil) } }
func reminder() step { return func(f *TodoFold) { f.Reminder() } }

func fold(steps ...step) TodoState {
	var f TodoFold
	for _, s := range steps {
		s(&f)
	}
	return f.State()
}

func TestTodoFold(t *testing.T) {
	working := func(c string, s TodoStatus) []TodoItem { return []TodoItem{todo(c, "Working", s)} }
	for _, tc := range []struct {
		name  string
		steps []step
		want  TodoState
	}{
		{"latest successful write wins", []step{
			write("call_1", "First", TodoPending), result("call_1", false), turn(),
			write("call_2", "Second", TodoInProgress), result("call_2", false), turn(), turn(),
		}, TodoState{Items: working("Second", TodoInProgress), TurnsSinceWrite: 2, TurnsSinceReminder: 5}},
		{"missing, failed and malformed writes are ignored", []step{
			write("call_good", "Good", TodoPending), result("call_good", false),
			write("call_missing", "Missing result", TodoInProgress),
			write("call_failed", "Failed", TodoInProgress), result("call_failed", true),
			call("call_bad_json", ToolTodoWrite, `{"todos":`), result("call_bad_json", false),
			call("call_invalid", ToolTodoWrite, `{"todos":[{"content":"x","status":"pending"}]}`), result("call_invalid", false),
			turn(),
		}, TodoState{Items: working("Good", TodoPending), TurnsSinceWrite: 5, TurnsSinceReminder: 6}},
		{"earlier result is not reused for a later duplicate id", []step{
			write("dup_call", "Earlier", TodoPending), result("dup_call", false),
			write("dup_call", "Later missing result", TodoInProgress), turn(),
		}, TodoState{Items: working("Earlier", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 3}},
		{"a result is for the latest call with its id", []step{
			write("dup", "Earlier", TodoPending), write("dup", "Later", TodoInProgress), result("dup", false),
		}, TodoState{Items: working("Later", TodoInProgress), TurnsSinceWrite: 0, TurnsSinceReminder: 2}},
		{"a result of another tool does not write", []step{
			write("w", "Task", TodoPending), result("w", false), call("x", "Shell", `{"todos":[]}`), result("x", false),
		}, TodoState{Items: working("Task", TodoPending), TurnsSinceWrite: 1, TurnsSinceReminder: 2}},
		{"completed-only write clears items", []step{
			write("call_done", "Done", TodoCompleted), result("call_done", false),
		}, TodoState{Items: []TodoItem{}, TurnsSinceWrite: 0, TurnsSinceReminder: 1}},
		{"empty write clears items", []step{
			write("w", "Task", TodoPending), result("w", false),
			call("e", ToolTodoWrite, `{"todos":[]}`), result("e", false),
		}, TodoState{Items: []TodoItem{}, TurnsSinceWrite: 0, TurnsSinceReminder: 2}},
		// biz CountsSinceReminder: write, ok, a1, reminder, a2, a3.
		{"counts since reminder", []step{
			write("call_1", "Task", TodoInProgress), result("call_1", false), turn(), reminder(), turn(), turn(),
		}, TodoState{Items: working("Task", TodoInProgress), TurnsSinceWrite: 3, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		// data TodoStateCountsHiddenReminderMarker: write, ok, 3 turns, reminder, 2 turns.
		{"hidden reminder marker", []step{
			write("call_1", "Task", TodoInProgress), result("call_1", false), turn(), turn(), turn(),
			reminder(), turn(), turn(),
		}, TodoState{Items: working("Task", TodoInProgress), TurnsSinceWrite: 5, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		{"only the latest reminder counts", []step{
			write("w", "Task", TodoPending), result("w", false), reminder(), turn(), reminder(), turn(),
		}, TodoState{Items: working("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: true}},
		{"tail reminder resets TurnsSinceReminder to zero", []step{
			write("w", "Task", TodoPending), result("w", false),
			turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(),
			reminder(),
		}, TodoState{Items: working("Task", TodoPending), TurnsSinceWrite: 10, TurnsSinceReminder: 0, RemindedSinceWrite: true}},
		{"compaction resets RemindedSinceWrite while keeping items and cadence", []step{
			write("w", "Task", TodoPending), result("w", false), turn(), reminder(),
			func(f *TodoFold) { f.Compact() }, turn(),
		}, TodoState{Items: working("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: false}},
		{"short reminder resets cadence without marking list visible", []step{
			write("w", "Task", TodoPending), result("w", false), turn(),
			func(f *TodoFold) { f.ShortReminder() }, turn(),
		}, TodoState{Items: working("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: false}},
		{"write with identical open items keeps RemindedSinceWrite true", []step{
			write("w1", "Task", TodoInProgress), result("w1", false), turn(), reminder(),
			call("w2", ToolTodoWrite, `{"todos":[{"content":"Done","activeForm":"Done","status":"completed"},{"content":"Task","activeForm":"Different activeForm","status":"in_progress"}]}`),
			result("w2", false), turn(),
		}, TodoState{Items: []TodoItem{todo("Done", "Done", TodoCompleted), todo("Task", "Different activeForm", TodoInProgress)},
			TurnsSinceWrite: 1, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		{"write changing open item status resets RemindedSinceWrite", []step{
			write("w1", "Task", TodoPending), result("w1", false), turn(), reminder(),
			write("w2", "Task", TodoInProgress), result("w2", false), turn(),
		}, TodoState{Items: working("Task", TodoInProgress), TurnsSinceWrite: 1, TurnsSinceReminder: 2, RemindedSinceWrite: false}},
		{"no history", nil, TodoState{Items: []TodoItem{}}},
	} {
		t.Run(tc.name, func(t *testing.T) { eq(t, fold(tc.steps...), tc.want) })
	}
}

func TestTodoFoldStateIsACopy(t *testing.T) {
	var f TodoFold
	write("w", "Task", TodoPending)(&f)
	f.Result("w", false)
	s := f.State()
	s.Items[0].Content = "changed"
	if f.State().Items[0].Content != "Task" {
		t.Fatal("State shares its items with the fold")
	}
}
