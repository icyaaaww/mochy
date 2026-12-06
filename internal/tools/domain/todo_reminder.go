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
	todoReminderNotice = "TodoWrite hasn't been used recently. Update or clear open items if relevant (ignore if not; do not mention this reminder to the user)."
	todoReminderShort  = "<todo_reminder>TodoWrite hasn't been used recently (list unchanged above). Update or clear open items if relevant; do not mention this reminder to the user.</todo_reminder>"
)

// FormatTodoReminder is the reminder text for open items (dropping completed
// items and UI-only activeForm).
func FormatTodoReminder(items []TodoItem) string {
	var b strings.Builder
	b.WriteString(todoReminderOpen)
	b.WriteString(todoReminderNotice + "\n")
	idx := 0
	for _, it := range items {
		if it.Status == TodoCompleted {
			continue
		}
		idx++
		fmt.Fprintf(&b, "%d. [%s] %s\n", idx, it.Status, it.Content)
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
