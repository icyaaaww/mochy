package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func todo(content string, s TodoStatus) TodoItem {
	return TodoItem{Content: content, Status: s}
}

func intPtr(n int) *int { return &n }

func TestValidateTodos(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []TodoItem
		want  string
	}{
		{"empty list", nil, ""},
		{"one in progress", []TodoItem{todo("a", TodoInProgress), todo("b", TodoPending)}, ""},
		{"two in progress rejected", []TodoItem{todo("a", TodoInProgress), todo("b", TodoInProgress)},
			"at most one step may be in_progress at a time (got 2)"},
		{"three in progress reports count", []TodoItem{todo("a", TodoInProgress), todo("b", TodoInProgress), todo("c", TodoInProgress)},
			"at most one step may be in_progress at a time (got 3)"},
		{"same content twice", []TodoItem{todo("a", TodoPending), todo("a", TodoPending)}, ""},
		{"empty content", []TodoItem{todo("", TodoPending)}, "todo[0]: content cannot be empty"},
		{"blank content", []TodoItem{todo("ok", TodoPending), todo("   ", TodoPending)}, "todo[1]: content cannot be empty"},
		{"invalid status", []TodoItem{todo("Do work", "cancelled")},
			`todo[0]: invalid status "cancelled", must be one of: pending, in_progress, completed`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTodos(tc.items)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("ValidateTodos = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, ErrTodoInvalid) || err.Error() != tc.want {
				t.Fatalf("ValidateTodos = %v, want %q wrapping ErrTodoInvalid", err, tc.want)
			}
		})
	}
}

func TestApplyTodoErrors(t *testing.T) {
	plan := []TodoItem{todo("Inspect", TodoCompleted), todo("Edit", TodoInProgress), todo("Test", TodoPending)}
	planText := "\n1. [completed] Inspect\n2. [in_progress] Edit\n3. [pending] Test\n"
	for _, tc := range []struct {
		name string
		prev []TodoItem
		args TodoArgs
		want string
	}{
		{
			"combine todos with advance (no plan)",
			nil,
			TodoArgs{Todos: []TodoItem{todo("A", TodoInProgress)}, Advance: true},
			"cannot combine todos with advance, done, or start; pass either todos or an incremental update",
		},
		{
			"combine todos with done (with plan)",
			plan,
			TodoArgs{Todos: []TodoItem{todo("A", TodoInProgress)}, Done: []int{1}},
			"cannot combine todos with advance, done, or start; pass either todos or an incremental update" + planText,
		},
		{
			"combine todos with start (with plan)",
			plan,
			TodoArgs{Todos: []TodoItem{}, Start: intPtr(1)},
			"cannot combine todos with advance, done, or start; pass either todos or an incremental update" + planText,
		},
		{
			"combine advance with done (with plan)",
			plan,
			TodoArgs{Advance: true, Done: []int{1}},
			"cannot combine advance with done or start" + planText,
		},
		{
			"combine advance with start (no plan)",
			nil,
			TodoArgs{Advance: true, Start: intPtr(2)},
			"cannot combine advance with done or start",
		},
		{
			"empty args (with plan)",
			plan,
			TodoArgs{},
			"provide todos to set the plan, advance: true to move to the next step, or done/start to update steps by number" + planText,
		},
		{
			"empty args (no plan)",
			nil,
			TodoArgs{},
			"provide todos to set the plan, advance: true to move to the next step, or done/start to update steps by number",
		},
		{
			"advance with no plan",
			nil,
			TodoArgs{Advance: true},
			"no active plan to advance; pass todos with the full plan first",
		},
		{
			"update with no plan",
			nil,
			TodoArgs{Done: []int{1}},
			"no active plan to update; pass todos with the full plan first",
		},
		{
			"done out of range includes numbered plan",
			plan,
			TodoArgs{Done: []int{4}},
			"done step 4 out of range (1..3)" + planText,
		},
		{
			"done zero out of range",
			plan,
			TodoArgs{Done: []int{0}},
			"done step 0 out of range (1..3)" + planText,
		},
		{
			"start out of range includes numbered plan",
			plan,
			TodoArgs{Start: intPtr(5)},
			"start step 5 out of range (1..3)" + planText,
		},
		{
			"step in both done and start includes numbered plan",
			plan,
			TodoArgs{Done: []int{2, 3}, Start: intPtr(3)},
			"step 3 cannot be in both done and start" + planText,
		},
		{
			"full list two in_progress",
			nil,
			TodoArgs{Todos: []TodoItem{todo("A", TodoInProgress), todo("B", TodoInProgress)}},
			"at most one step may be in_progress at a time (got 2)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ApplyTodo(tc.prev, tc.args)
			if !errors.Is(err, ErrTodoInvalid) || err.Error() != tc.want {
				t.Fatalf("ApplyTodo err = %v, want %q wrapping ErrTodoInvalid", err, tc.want)
			}
		})
	}
}

func TestApplyTodoFullModes(t *testing.T) {
	// Init from empty
	tr, err := ApplyTodo(nil, TodoArgs{Todos: []TodoItem{
		todo("Inspect", TodoInProgress),
		todo("Fix", TodoPending),
	}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr.Action, TodoActionInit)
	eq(t, tr.Active, &TodoDisplayStep{Step: 1, Content: "Inspect"})
	eq(t, tr.Started, &TodoDisplayStep{Step: 1, Content: "Inspect"})
	eq(t, len(tr.Completed), 0)
	eq(t, FormatTodoResult(tr), "Plan shown (2 steps; active: #1 Inspect).")

	// Replace keeping #1 active with same content leaves Started nil
	trSameActive, err := ApplyTodo(tr.Open, TodoArgs{Todos: []TodoItem{
		todo("Inspect", TodoInProgress),
		todo("Fix", TodoPending),
		todo("Verify", TodoPending),
	}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trSameActive.Action, TodoActionReplace)
	eq(t, trSameActive.Active, &TodoDisplayStep{Step: 1, Content: "Inspect"})
	eq(t, trSameActive.Started, (*TodoDisplayStep)(nil))

	// Replace with newly completed step and newly active step sets Started
	tr2, err := ApplyTodo(tr.Open, TodoArgs{Todos: []TodoItem{
		todo("Inspect", TodoCompleted),
		todo("Fix", TodoInProgress),
		todo("Verify", TodoPending),
	}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr2.Action, TodoActionReplace)
	eq(t, tr2.Active, &TodoDisplayStep{Step: 2, Content: "Fix"})
	eq(t, tr2.Started, &TodoDisplayStep{Step: 2, Content: "Fix"})
	eq(t, tr2.Completed, []TodoDisplayStep{{Step: 1, Content: "Inspect"}})
	eq(t, FormatTodoResult(tr2), "Plan shown (3 steps; active: #2 Fix).")

	// Complete keeps Items intact while Open is cleared
	tr3, err := ApplyTodo(tr2.Open, TodoArgs{Todos: []TodoItem{
		todo("Inspect", TodoCompleted),
		todo("Fix", TodoCompleted),
		todo("Verify", TodoCompleted),
	}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr3.Action, TodoActionComplete)
	eq(t, tr3.Started, (*TodoDisplayStep)(nil))
	eq(t, len(tr3.Items), 3)
	eq(t, tr3.Open, []TodoItem{})
	eq(t, tr3.Completed, []TodoDisplayStep{{Step: 2, Content: "Fix"}, {Step: 3, Content: "Verify"}})
	eq(t, FormatTodoResult(tr3), "All 3 steps completed. Write your closing response to the user now.")

	// Single-step completion wording
	trOne, err := ApplyTodo(nil, TodoArgs{Todos: []TodoItem{todo("Done", TodoCompleted)}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trOne.Action, TodoActionComplete)
	eq(t, FormatTodoResult(trOne), "Plan completed (1 step). Write your closing response to the user now.")

	// Clear produces non-nil empty Todos slice in Display JSON
	trClear, err := ApplyTodo(tr2.Open, TodoArgs{Todos: []TodoItem{}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trClear.Action, TodoActionClear)
	eq(t, FormatTodoResult(trClear), "Plan cleared.")
	dispJSON, err := json.Marshal(trClear.Display())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, string(dispJSON), `{"action":"clear","todos":[]}`)
}

func TestApplyTodoAdvance(t *testing.T) {
	// Advance from step 1 -> step 2
	prev := []TodoItem{todo("Inspect", TodoInProgress), todo("Edit", TodoPending), todo("Test", TodoPending)}
	tr, err := ApplyTodo(prev, TodoArgs{Advance: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr.Action, TodoActionAdvance)
	eq(t, tr.Items, []TodoItem{todo("Inspect", TodoCompleted), todo("Edit", TodoInProgress), todo("Test", TodoPending)})
	eq(t, tr.Active, &TodoDisplayStep{Step: 2, Content: "Edit"})
	eq(t, tr.Started, &TodoDisplayStep{Step: 2, Content: "Edit"})
	eq(t, tr.Completed, []TodoDisplayStep{{Step: 1, Content: "Inspect"}})
	eq(t, FormatTodoResult(tr), "Step #1 completed; now on #2: Edit.")

	// Advance wraps around to earlier pending step
	wrapPrev := []TodoItem{todo("Skipped", TodoPending), todo("Middle", TodoCompleted), todo("Last", TodoInProgress)}
	trWrap, err := ApplyTodo(wrapPrev, TodoArgs{Advance: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trWrap.Action, TodoActionAdvance)
	eq(t, trWrap.Active, &TodoDisplayStep{Step: 1, Content: "Skipped"})
	eq(t, trWrap.Started, &TodoDisplayStep{Step: 1, Content: "Skipped"})
	eq(t, trWrap.Completed, []TodoDisplayStep{{Step: 3, Content: "Last"}})
	eq(t, FormatTodoResult(trWrap), "Step #3 completed; now on #1: Skipped.")

	// Advance with no active starts first pending
	noActive := []TodoItem{todo("Done", TodoCompleted), todo("Next", TodoPending)}
	trStart, err := ApplyTodo(noActive, TodoArgs{Advance: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trStart.Action, TodoActionAdvance)
	eq(t, trStart.Active, &TodoDisplayStep{Step: 2, Content: "Next"})
	eq(t, trStart.Started, &TodoDisplayStep{Step: 2, Content: "Next"})
	eq(t, len(trStart.Completed), 0)
	eq(t, FormatTodoResult(trStart), "Now on #2: Next.")

	// Advance on last remaining step completes the plan
	lastPrev := []TodoItem{todo("Inspect", TodoCompleted), todo("Edit", TodoInProgress)}
	trDone, err := ApplyTodo(lastPrev, TodoArgs{Advance: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trDone.Action, TodoActionComplete)
	eq(t, trDone.Started, (*TodoDisplayStep)(nil))
	eq(t, trDone.Open, []TodoItem{})
	eq(t, trDone.Items, []TodoItem{todo("Inspect", TodoCompleted), todo("Edit", TodoCompleted)})
	eq(t, trDone.Completed, []TodoDisplayStep{{Step: 2, Content: "Edit"}})
	eq(t, FormatTodoResult(trDone), "All 2 steps completed. Write your closing response to the user now.")
}

func TestApplyTodoUpdate(t *testing.T) {
	prev := []TodoItem{
		todo("One", TodoInProgress),
		todo("Two", TodoPending),
		todo("Three", TodoPending),
		todo("Four", TodoPending),
	}
	// Completing a non-active step while #1 remains active keeps Active=#1 and Started=nil
	trDoneOnly, err := ApplyTodo(prev, TodoArgs{Done: []int{2}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trDoneOnly.Action, TodoActionUpdate)
	eq(t, trDoneOnly.Active, &TodoDisplayStep{Step: 1, Content: "One"})
	eq(t, trDoneOnly.Started, (*TodoDisplayStep)(nil))
	eq(t, trDoneOnly.Completed, []TodoDisplayStep{{Step: 2, Content: "Two"}})
	doneOnlyJSON, err := json.Marshal(trDoneOnly.Display())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doneOnlyJSON), `"started"`) {
		t.Fatalf("display JSON unexpectedly carried started: %s", doneOnlyJSON)
	}

	// Redundant start on already-active #1 leaves Started=nil
	trRedundantStart, err := ApplyTodo(prev, TodoArgs{Start: intPtr(1)})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trRedundantStart.Active, &TodoDisplayStep{Step: 1, Content: "One"})
	eq(t, trRedundantStart.Started, (*TodoDisplayStep)(nil))

	// Mark done out of order and start another (suspending previous in_progress)
	tr, err := ApplyTodo(prev, TodoArgs{Done: []int{2, 2}, Start: intPtr(4)})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr.Action, TodoActionUpdate)
	eq(t, tr.Items, []TodoItem{
		todo("One", TodoPending),
		todo("Two", TodoCompleted),
		todo("Three", TodoPending),
		todo("Four", TodoInProgress),
	})
	eq(t, tr.Completed, []TodoDisplayStep{{Step: 2, Content: "Two"}})
	eq(t, tr.Active, &TodoDisplayStep{Step: 4, Content: "Four"})
	eq(t, tr.Started, &TodoDisplayStep{Step: 4, Content: "Four"})
	eq(t, FormatTodoResult(tr), "Step #2 completed; now on #4: Four.")

	// Mark multiple done without start (leaving pending items)
	trMulti, err := ApplyTodo(tr.Open, TodoArgs{Done: []int{1, 4}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trMulti.Action, TodoActionUpdate)
	eq(t, trMulti.Active, (*TodoDisplayStep)(nil))
	eq(t, trMulti.Started, (*TodoDisplayStep)(nil))
	eq(t, trMulti.Completed, []TodoDisplayStep{{Step: 1, Content: "One"}, {Step: 4, Content: "Four"}})
	eq(t, FormatTodoResult(trMulti), "Steps #1, #4 completed (1 pending).")

	// Mark last remaining step done completes plan
	trFin, err := ApplyTodo(trMulti.Open, TodoArgs{Done: []int{3}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, trFin.Action, TodoActionComplete)
	eq(t, trFin.Open, []TodoItem{})
	eq(t, FormatTodoResult(trFin), "All 4 steps completed. Write your closing response to the user now.")
}

func TestApplyTodoJSONLegacyActiveForm(t *testing.T) {
	tr, err := ApplyTodoJSON(nil, `{"todos":[{"content":"Inspect","activeForm":"Inspecting","status":"in_progress"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, tr.Action, TodoActionInit)
	eq(t, tr.Items, []TodoItem{todo("Inspect", TodoInProgress)})
	eq(t, FormatTodoResult(tr), "Plan shown (1 step; active: #1 Inspect).")

	_, err = ApplyTodoJSON(nil, `{"todos":`)
	if !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("malformed JSON err = %v, want ErrTodoInvalid", err)
	}
}

func TestAllTodosCompleted(t *testing.T) {
	if !AllTodosCompleted([]TodoItem{todo("Done", TodoCompleted)}) {
		t.Fatal("completed-only list should be done")
	}
	if AllTodosCompleted([]TodoItem{todo("Pending", TodoPending)}) {
		t.Fatal("pending list should not be done")
	}
}

func TestIsToolErrorResult(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{`{"error":"bad input"}`, true},
		{` {"error":null} `, true},
		{`[error] tool call failed`, true},
		{`  [error] padded`, true},
		{`Todos have been modified successfully`, false},
		{`{"ok":true}`, false},
		{`[1,2]`, false},
	} {
		if got := IsToolErrorResult(tc.text); got != tc.want {
			t.Errorf("IsToolErrorResult(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

func TestTodoReminderDue(t *testing.T) {
	open := []TodoItem{todo("Run tests", TodoInProgress)}
	n := TodoReminderTurnTrigger
	for _, tc := range []struct {
		name string
		s    TodoState
		want bool
	}{
		{"both at trigger", TodoState{Items: open, TurnsSinceWrite: n, TurnsSinceReminder: n}, true},
		{"write too recent", TodoState{Items: open, TurnsSinceWrite: n - 1, TurnsSinceReminder: n}, false},
		{"reminder too recent", TodoState{Items: open, TurnsSinceWrite: n, TurnsSinceReminder: n - 1}, false},
		{"empty list", TodoState{TurnsSinceWrite: n, TurnsSinceReminder: n}, false},
		{"all completed items", TodoState{Items: []TodoItem{todo("Done", TodoCompleted)}, TurnsSinceWrite: n, TurnsSinceReminder: n}, false},
	} {
		if got := TodoReminderDue(tc.s); got != tc.want {
			t.Errorf("%s: TodoReminderDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFormatNumberedTodosAndReminder(t *testing.T) {
	items := []TodoItem{
		todo("Done task", TodoCompleted),
		todo("Run tests", TodoInProgress),
		todo("Ship", TodoPending),
	}
	eq(t, FormatNumberedTodos(items), "1. [completed] Done task\n2. [in_progress] Run tests\n3. [pending] Ship\n")

	got := FormatTodoReminder(items)
	want := "<todo_reminder>\n" + todoReminderNotice + "\n" +
		"2. [in_progress] Run tests\n3. [pending] Ship\n</todo_reminder>"
	if got != want {
		t.Fatalf("FormatTodoReminder =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "activeForm") || strings.Contains(got, "Done task") {
		t.Fatalf("reminder kept completed item or activeForm:\n%s", got)
	}
	for _, needle := range []string{`{"advance": true}`, `{"done": [...], "start": N}`, `{"todos": [...]}`} {
		if !strings.Contains(got, needle) {
			t.Fatalf("reminder lacks %q:\n%s", needle, got)
		}
	}
	if !strings.Contains(got, "hasn't been used recently") || !IsTodoReminderText(got) || !IsFullTodoReminderText(got) {
		t.Fatalf("reminder text not recognised: %q", got)
	}
	short := FormatTodoReminderShort()
	if !IsTodoReminderText(short) || IsFullTodoReminderText(short) || strings.Contains(short, "\n") {
		t.Fatalf("short reminder text = %q", short)
	}
	if IsTodoReminderText("<memory>x</memory>") {
		t.Fatal("other injections are not reminders")
	}
}

func eq(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
