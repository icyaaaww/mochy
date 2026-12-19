package tool

// TodoStatus is where a todo item stands.
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

// Valid reports whether s is one of the defined todo statuses.
func (s TodoStatus) Valid() bool {
	return s == TodoPending || s == TodoInProgress || s == TodoCompleted
}

// TodoItem is one entry of a branch's todo list. Historical JSON containing
// an "activeForm" field is silently ignored on unmarshal.
type TodoItem struct {
	Content string     `json:"content"`
	Status  TodoStatus `json:"status"`
}
