package domain

import (
	"fmt"
	"strings"
)

const (
	todoReminderPrefix = "<todo_reminder>"
	todoReminderOpen   = "<todo_reminder>\n"
	todoReminderClose  = "</todo_reminder>"
)

const (
	todoReminderNotice = `update_plan hasn't been used recently. Update progress with {"advance": true}, {"done": [...], "start": N}, or a revised {"todos": [...]} if relevant (ignore if not; do not mention this reminder to the user).`
	todoReminderShort  = `<todo_reminder>update_plan hasn't been used recently (list unchanged above). Update progress with {"advance": true}, {"done": [...], "start": N}, or a revised {"todos": [...]} if relevant; do not mention this reminder to the user.</todo_reminder>`
)

// FormatNumberedTodos formats every item as a 1-based line
// ("1. [status] content\n"), matching the step numbers accepted by update_plan's
// done and start arguments.
func FormatNumberedTodos(items []TodoItem) string {
	var b strings.Builder
	for i, it := range items {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, it.Status, it.Content)
	}
	return b.String()
}

// FormatTodoReminder is the reminder text for open items, preserving each
// item's 1-based step number while omitting completed items.
func FormatTodoReminder(items []TodoItem) string {
	var b strings.Builder
	b.WriteString(todoReminderOpen)
	b.WriteString(todoReminderNotice + "\n")
	for i, it := range items {
		if it.Status == TodoCompleted {
			continue
		}
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, it.Status, it.Content)
	}
	b.WriteString(todoReminderClose)
	return b.String()
}

// FormatTodoReminderShort is the single-line reminder emitted when the todo
// list has not changed since a full reminder already visible in the segment.
func FormatTodoReminderShort() string {
	return todoReminderShort
}

// IsTodoReminderText reports whether an injected node's text is any todo
// reminder (full or single-line), which is how the fold tracks cadence.
func IsTodoReminderText(text string) bool {
	return strings.HasPrefix(text, todoReminderPrefix)
}

// IsFullTodoReminderText reports whether text is a full todo reminder listing
// open items (as opposed to the single-line unchanged reminder).
func IsFullTodoReminderText(text string) bool {
	return strings.HasPrefix(text, todoReminderOpen)
}
