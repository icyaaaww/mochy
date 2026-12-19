package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// step is one history node as the fold sees it.
type step func(*TodoFold)

func write(id, content string, s TodoStatus) step {
	args := `{"todos":[{"content":"` + content + `","status":"` + string(s) + `"}]}`
	return func(f *TodoFold) { f.Assistant([]TodoCall{{ID: id, Name: ToolUpdatePlan, Args: args}}) }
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
	one := func(c string, s TodoStatus) []TodoItem { return []TodoItem{todo(c, s)} }
	for _, tc := range []struct {
		name  string
		steps []step
		want  TodoState
	}{
		{"latest successful write wins", []step{
			write("call_1", "First", TodoPending), result("call_1", false), turn(),
			write("call_2", "Second", TodoInProgress), result("call_2", false), turn(), turn(),
		}, TodoState{Items: one("Second", TodoInProgress), TurnsSinceWrite: 2, TurnsSinceReminder: 5}},
		{"legacy activeForm json still folds cleanly", []step{
			call("c1", "TodoWrite", `{"todos":[{"content":"Legacy","activeForm":"Working","status":"in_progress"}]}`),
			result("c1", false),
		}, TodoState{Items: one("Legacy", TodoInProgress), TurnsSinceWrite: 0, TurnsSinceReminder: 1}},
		{"missing, failed and malformed writes are ignored", []step{
			write("call_good", "Good", TodoPending), result("call_good", false),
			write("call_missing", "Missing result", TodoInProgress),
			write("call_failed", "Failed", TodoInProgress), result("call_failed", true),
			call("call_bad_json", ToolUpdatePlan, `{"todos":`), result("call_bad_json", false),
			call("call_invalid", ToolUpdatePlan, `{"todos":[{"content":"","status":"pending"}]}`), result("call_invalid", false),
			call("call_two_active", ToolUpdatePlan, `{"todos":[{"content":"a","status":"in_progress"},{"content":"b","status":"in_progress"}]}`), result("call_two_active", false),
			turn(),
		}, TodoState{Items: one("Good", TodoPending), TurnsSinceWrite: 6, TurnsSinceReminder: 7}},
		{"incremental advance and done/start fold across turns", []step{
			call("c1", ToolUpdatePlan, `{"todos":[{"content":"A","status":"in_progress"},{"content":"B","status":"pending"},{"content":"C","status":"pending"}]}`),
			result("c1", false),
			call("c2", ToolUpdatePlan, `{"advance":true}`), result("c2", false),
			call("c3", ToolUpdatePlan, `{"done":[2],"start":3}`), result("c3", false),
		}, TodoState{
			Items:              []TodoItem{todo("A", TodoCompleted), todo("B", TodoCompleted), todo("C", TodoInProgress)},
			TurnsSinceWrite:    0,
			TurnsSinceReminder: 3,
		}},
		{"incremental advance completing final step clears open items", []step{
			call("c1", ToolUpdatePlan, `{"todos":[{"content":"A","status":"in_progress"}]}`), result("c1", false),
			call("c2", ToolUpdatePlan, `{"advance":true}`), result("c2", false),
		}, TodoState{Items: []TodoItem{}, TurnsSinceWrite: 0, TurnsSinceReminder: 2}},
		{"out-of-order results replay incremental writes in callPos order", []step{
			func(f *TodoFold) {
				f.Assistant([]TodoCall{
					{ID: "c1", Name: ToolUpdatePlan, Args: `{"todos":[{"content":"A","status":"in_progress"},{"content":"B","status":"pending"}]}`},
					{ID: "c2", Name: ToolUpdatePlan, Args: `{"advance":true}`},
				})
			},
			result("c2", false), // arrives before c1
			result("c1", false),
		}, TodoState{
			Items:              []TodoItem{todo("A", TodoCompleted), todo("B", TodoInProgress)},
			TurnsSinceWrite:    0,
			TurnsSinceReminder: 1,
		}},
		{"earlier result is not reused for a later duplicate id", []step{
			write("dup_call", "Earlier", TodoPending), result("dup_call", false),
			write("dup_call", "Later missing result", TodoInProgress), turn(),
		}, TodoState{Items: one("Earlier", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 3}},
		{"a result is for the latest call with its id", []step{
			write("dup", "Earlier", TodoPending), write("dup", "Later", TodoInProgress), result("dup", false),
		}, TodoState{Items: one("Later", TodoInProgress), TurnsSinceWrite: 0, TurnsSinceReminder: 2}},
		{"a result of another tool does not write", []step{
			write("w", "Task", TodoPending), result("w", false), call("x", "Shell", `{"todos":[]}`), result("x", false),
		}, TodoState{Items: one("Task", TodoPending), TurnsSinceWrite: 1, TurnsSinceReminder: 2}},
		{"completed-only write clears items", []step{
			write("call_done", "Done", TodoCompleted), result("call_done", false),
		}, TodoState{Items: []TodoItem{}, TurnsSinceWrite: 0, TurnsSinceReminder: 1}},
		{"empty write clears items", []step{
			write("w", "Task", TodoPending), result("w", false),
			call("e", ToolUpdatePlan, `{"todos":[]}`), result("e", false),
		}, TodoState{Items: []TodoItem{}, TurnsSinceWrite: 0, TurnsSinceReminder: 2}},
		// biz CountsSinceReminder: write, ok, a1, reminder, a2, a3.
		{"counts since reminder", []step{
			write("call_1", "Task", TodoInProgress), result("call_1", false), turn(), reminder(), turn(), turn(),
		}, TodoState{Items: one("Task", TodoInProgress), TurnsSinceWrite: 3, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		// data TodoStateCountsHiddenReminderMarker: write, ok, 3 turns, reminder, 2 turns.
		{"hidden reminder marker", []step{
			write("call_1", "Task", TodoInProgress), result("call_1", false), turn(), turn(), turn(),
			reminder(), turn(), turn(),
		}, TodoState{Items: one("Task", TodoInProgress), TurnsSinceWrite: 5, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		{"only the latest reminder counts", []step{
			write("w", "Task", TodoPending), result("w", false), reminder(), turn(), reminder(), turn(),
		}, TodoState{Items: one("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: true}},
		{"tail reminder resets TurnsSinceReminder to zero", []step{
			write("w", "Task", TodoPending), result("w", false),
			turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(), turn(),
			reminder(),
		}, TodoState{Items: one("Task", TodoPending), TurnsSinceWrite: 10, TurnsSinceReminder: 0, RemindedSinceWrite: true}},
		{"compaction resets RemindedSinceWrite while keeping items and cadence", []step{
			write("w", "Task", TodoPending), result("w", false), turn(), reminder(),
			func(f *TodoFold) { f.Compact() }, turn(),
		}, TodoState{Items: one("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: false}},
		{"short reminder resets cadence without marking list visible", []step{
			write("w", "Task", TodoPending), result("w", false), turn(),
			func(f *TodoFold) { f.ShortReminder() }, turn(),
		}, TodoState{Items: one("Task", TodoPending), TurnsSinceWrite: 2, TurnsSinceReminder: 1, RemindedSinceWrite: false}},
		{"write with identical open items keeps RemindedSinceWrite true", []step{
			write("w1", "Task", TodoInProgress), result("w1", false), turn(), reminder(),
			call("w2", ToolUpdatePlan, `{"todos":[{"content":"Done","status":"completed"},{"content":"Task","status":"in_progress"}]}`),
			result("w2", false), turn(),
		}, TodoState{Items: []TodoItem{todo("Done", TodoCompleted), todo("Task", TodoInProgress)},
			TurnsSinceWrite: 1, TurnsSinceReminder: 2, RemindedSinceWrite: true}},
		{"write changing open item status resets RemindedSinceWrite", []step{
			write("w1", "Task", TodoPending), result("w1", false), turn(), reminder(),
			write("w2", "Task", TodoInProgress), result("w2", false), turn(),
		}, TodoState{Items: one("Task", TodoInProgress), TurnsSinceWrite: 1, TurnsSinceReminder: 2, RemindedSinceWrite: false}},
		{"no history", nil, TodoState{Items: []TodoItem{}}},
	} {
		t.Run(tc.name, func(t *testing.T) { eq(t, fold(tc.steps...), tc.want) })
	}
}

func TestFoldTodoEntriesAndTimeline(t *testing.T) {
	entries := []wire.PathEntry{
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 2},
			Entry: wire.Node{
				Role:  wire.RoleAssistant,
				Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "TodoWrite", Args: `{"todos":[{"content":"Inspect","status":"in_progress"},{"content":"Fix","status":"pending"}]}`}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 3},
			Entry: wire.Node{
				Role:  wire.RoleTool,
				Parts: wire.Parts{wire.ToolResult{CallID: "c1", Status: wire.ToolOK, Content: "Plan shown (2 steps; active: #1 Inspect)."}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 4},
			Entry: wire.Node{
				Role:       wire.RoleAssistant,
				Superseded: true,
				Parts:      wire.Parts{wire.ToolCall{CallID: "sup", Name: ToolUpdatePlan, Args: `{"todos":[]}`}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 5},
			Entry: wire.Node{
				Role:  wire.RoleAssistant,
				Parts: wire.Parts{wire.ToolCall{CallID: "c2", Name: ToolUpdatePlan, Args: `{"advance":true}`}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 6},
			Entry: wire.Node{
				Role:  wire.RoleTool,
				Parts: wire.Parts{wire.ToolResult{CallID: "c2", Status: wire.ToolOK, Content: "Step #1 completed; now on #2: Fix."}},
			},
		},
		{
			Ref:   wire.NodeRef{Branch: "b", Seq: 7},
			Entry: wire.Node{Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "<todo_reminder>\nold\n</todo_reminder>"}}},
		},
	}

	wantItems := []TodoItem{todo("Inspect", TodoCompleted), todo("Fix", TodoInProgress)}
	eq(t, FoldTimelineTodos(entries), wantItems)

	st := FoldTodoEntries(entries)
	eq(t, st.Items, wantItems)
	eq(t, st.RemindedSinceWrite, true)

	// Passing segmentUpTo matching seq 7 resets RemindedSinceWrite.
	stCompact := FoldTodoEntries(entries, wire.NodeRef{Branch: "b", Seq: kernel.Seq(7)})
	eq(t, stCompact.Items, wantItems)
	eq(t, stCompact.RemindedSinceWrite, false)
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

func TestFoldTodosBefore(t *testing.T) {
	entries := []wire.PathEntry{
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 2},
			Entry: wire.Node{
				ID:   "a1",
				Role: wire.RoleAssistant,
				Parts: wire.Parts{
					wire.ToolCall{CallID: "c0", Name: ToolUpdatePlan, Args: `{"todos":[{"content":"S1","status":"in_progress"},{"content":"S2","status":"pending"},{"content":"S3","status":"pending"}]}`},
				},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 3},
			Entry: wire.Node{
				ID:    "t0",
				Role:  wire.RoleTool,
				Parts: wire.Parts{wire.ToolResult{CallID: "c0", Status: wire.ToolOK, Content: "Plan shown."}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 4},
			Entry: wire.Node{
				ID:         "a2",
				Role:       wire.RoleAssistant,
				Superseded: true,
				Parts:      wire.Parts{wire.ToolCall{CallID: "sup", Name: ToolUpdatePlan, Args: `{"todos":[]}`}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 5},
			Entry: wire.Node{
				ID:   "a2",
				Role: wire.RoleAssistant,
				Parts: wire.Parts{
					wire.Text{Text: "advancing"},
					wire.ToolCall{CallID: "c1", Name: ToolUpdatePlan, Args: `{"advance":true}`}, // ordinal 0 (committed OK below)
					wire.ToolCall{CallID: "c2", Name: "Read", Args: `{"path":"a.go"}`},          // ordinal 1 (other tool)
					wire.ToolCall{CallID: "c3", Name: ToolUpdatePlan, Args: `{"advance":true}`}, // ordinal 2 (committed error below)
					wire.ToolCall{CallID: "c4", Name: ToolUpdatePlan, Args: `{"done":[2]}`},     // ordinal 3 (not yet committed)
					wire.ToolCall{CallID: "c5", Name: ToolUpdatePlan, Args: `{"start":3}`},      // ordinal 4
				},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 6},
			Entry: wire.Node{
				ID:    "t1",
				Role:  wire.RoleTool,
				Parts: wire.Parts{wire.ToolResult{CallID: "c1", Status: wire.ToolOK, Content: "Step #1 completed; now on #2: S2."}},
			},
		},
		{
			Ref: wire.NodeRef{Branch: "b", Seq: 7},
			Entry: wire.Node{
				ID:    "t3",
				Role:  wire.RoleTool,
				Parts: wire.Parts{wire.ToolResult{CallID: "c3", Status: wire.ToolError, Content: `{"error":"boom"}`}},
			},
		},
	}

	// Ordinal 0 sees pre-round committed list only (does not double-apply c1).
	eq(t, FoldTodosBefore(entries, "a2", 0), []TodoItem{
		todo("S1", TodoInProgress), todo("S2", TodoPending), todo("S3", TodoPending),
	})
	// Ordinal 1 & 2 see c1 applied exactly once despite t1 already committed in entries[roundIdx+1:].
	wantAfterC1 := []TodoItem{
		todo("S1", TodoCompleted), todo("S2", TodoInProgress), todo("S3", TodoPending),
	}
	eq(t, FoldTodosBefore(entries, "a2", 1), wantAfterC1)
	eq(t, FoldTodosBefore(entries, "a2", 2), wantAfterC1)
	// Ordinal 3 skips failed c3 (t3 has ToolError).
	eq(t, FoldTodosBefore(entries, "a2", 3), wantAfterC1)
	// Ordinal 4 sees c1 + c4 (skipping failed c3).
	eq(t, FoldTodosBefore(entries, "a2", 4), []TodoItem{
		todo("S1", TodoCompleted), todo("S2", TodoCompleted), todo("S3", TodoPending),
	})
	// Unknown node falls back to full FoldTimelineTodos(entries).
	eq(t, FoldTodosBefore(entries, "missing", 0), wantAfterC1)
}
