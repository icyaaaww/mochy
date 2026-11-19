package domain

import (
	"fmt"
	"strings"
)

const (
	todoReminderOpen  = "<todo_reminder>\n"
	todoReminderClose = "</todo_reminder>"
)

const todoReminderNotice = "The TodoWrite tool hasn't been used recently. If you're working on tasks that would " +
	"benefit from tracking progress, consider using TodoWrite to track progress. Also consider cleaning up the todo " +
	"list if it has become stale and no longer matches what you are working on. Only use it if it's relevant to " +
	"the current work. This is just a gentle reminder - ignore if not applicable. Do not mention this reminder to the user."

// FormatTodoReminder is the reminder text for items.
func FormatTodoReminder(items []TodoItem) string {
	var b strings.Builder
	b.WriteString(todoReminderOpen)
	b.WriteString(todoReminderNotice + "\n")
	for i, it := range items {
		fmt.Fprintf(&b, "%d. [%s] %s", i+1, it.Status, it.Content)
		if it.ActiveForm != "" {
			fmt.Fprintf(&b, " (activeForm: %s)", it.ActiveForm)
		}
		b.WriteByte('\n')
	}
	b.WriteString(todoReminderClose)
	return b.String()
}

// IsTodoReminderText reports whether an injected node's text is a todo
// reminder, which is how the fold tells reminders from other injections.
func IsTodoReminderText(text string) bool {
	return strings.HasPrefix(text, todoReminderOpen)
}
