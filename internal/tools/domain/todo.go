package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ToolTodoWrite is the tool whose results the todo state folds.
const ToolTodoWrite = "TodoWrite"

// TodoStatus is where a todo item stands.
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

func (s TodoStatus) valid() bool {
	return s == TodoPending || s == TodoInProgress || s == TodoCompleted
}

// TodoItem is one entry of a todo list. ActiveForm is the present
// continuous form shown while the item is in progress.
type TodoItem struct {
	Content    string     `json:"content"`
	Status     TodoStatus `json:"status"`
	ActiveForm string     `json:"activeForm"`
}

// TodoArgs are the arguments of TodoWrite: always the whole list.
type TodoArgs struct {
	Todos []TodoItem `json:"todos"`
}

// ValidateTodos checks every item; the error wraps ErrTodoInvalid and names
// the first bad item.
func ValidateTodos(items []TodoItem) error {
	for i, it := range items {
		switch {
		case strings.TrimSpace(it.Content) == "":
			return todoError(fmt.Sprintf("todo[%d]: content cannot be empty", i))
		case strings.TrimSpace(it.ActiveForm) == "":
			return todoError(fmt.Sprintf("todo[%d]: activeForm cannot be empty", i))
		case !it.Status.valid():
			return todoError(fmt.Sprintf("todo[%d]: invalid status %q, must be one of: pending, in_progress, completed",
				i, it.Status))
		}
	}
	return nil
}

// todoError is a validation failure worded as the model reads it.
type todoError string

func (e todoError) Error() string { return string(e) }
func (todoError) Unwrap() error   { return ErrTodoInvalid }

// AllTodosCompleted reports whether no item is open; true for an empty list.
func AllTodosCompleted(items []TodoItem) bool {
	for _, it := range items {
		if it.Status != TodoCompleted {
			return false
		}
	}
	return true
}

// normalize is the list a valid write leaves: a list whose items are all
// completed is cleared, so a finished list does not keep coming back.
func normalize(items []TodoItem) []TodoItem {
	if AllTodosCompleted(items) {
		return []TodoItem{}
	}
	return append([]TodoItem{}, items...)
}

// IsToolErrorResult reports whether a tool result's text is an error: a
// JSON object with an "error" field, or text starting with "[error]".
func IsToolErrorResult(text string) bool {
	trimmed := strings.TrimSpace(text)
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
		_, ok := payload["error"]
		return ok
	}
	return strings.HasPrefix(trimmed, "[error]")
}

// TodoResultText is what a successful TodoWrite returns to the model.
const TodoResultText = "Todos have been modified successfully. Ensure that you continue to use the todo list " +
	"to track your progress. Please proceed with the current tasks if applicable"
