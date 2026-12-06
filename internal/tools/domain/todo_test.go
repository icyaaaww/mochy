package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func todo(content, active string, s TodoStatus) TodoItem {
	return TodoItem{Content: content, ActiveForm: active, Status: s}
}

func TestValidateTodos(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []TodoItem
		want  string
	}{
		{"empty list", nil, ""},
		{"two in progress", []TodoItem{todo("a", "A", TodoInProgress), todo("b", "B", TodoInProgress)}, ""},
		{"same content twice", []TodoItem{todo("a", "A", TodoPending), todo("a", "A", TodoPending)}, ""},
		{"empty content", []TodoItem{todo("", "Doing work", TodoPending)}, "todo[0]: content cannot be empty"},
		{"blank active form", []TodoItem{todo("ok", "A", TodoPending), todo("Do work", " ", TodoPending)},
			"todo[1]: activeForm cannot be empty"},
		{"invalid status", []TodoItem{todo("Do work", "Doing work", "cancelled")},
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

func TestAllTodosCompleted(t *testing.T) {
	if !AllTodosCompleted([]TodoItem{todo("Done", "Done", TodoCompleted)}) {
		t.Fatal("completed-only list should be done")
	}
	if AllTodosCompleted([]TodoItem{todo("Pending", "Working", TodoPending)}) {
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
	open := []TodoItem{todo("Run tests", "Running tests", TodoInProgress)}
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
		{"all completed items", TodoState{Items: []TodoItem{todo("Done", "Done", TodoCompleted)}, TurnsSinceWrite: n, TurnsSinceReminder: n}, false},
	} {
		if got := TodoReminderDue(tc.s); got != tc.want {
			t.Errorf("%s: TodoReminderDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFormatTodoReminder(t *testing.T) {
	got := FormatTodoReminder([]TodoItem{
		todo("Done task", "Finishing", TodoCompleted),
		todo("Run tests", "Running tests", TodoInProgress),
		{Content: "Ship", Status: TodoPending},
	})
	want := "<todo_reminder>\n" + todoReminderNotice + "\n" +
		"1. [in_progress] Run tests\n2. [pending] Ship\n</todo_reminder>"
	if got != want {
		t.Fatalf("FormatTodoReminder =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "activeForm") || strings.Contains(got, "Done task") {
		t.Fatalf("reminder kept completed item or activeForm:\n%s", got)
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
