package tool

import (
	"encoding/json"
	"testing"
)

func TestTodoStatusValid(t *testing.T) {
	for _, s := range []TodoStatus{TodoPending, TodoInProgress, TodoCompleted} {
		if !s.Valid() {
			t.Errorf("%q.Valid() = false, want true", s)
		}
	}
	for _, s := range []TodoStatus{"", "cancelled", "done", "PENDING"} {
		if s.Valid() {
			t.Errorf("%q.Valid() = true, want false", s)
		}
	}
}

func TestTodoItemIgnoresLegacyActiveForm(t *testing.T) {
	var it TodoItem
	raw := `{"content":"Run tests","status":"in_progress","activeForm":"Running tests"}`
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if it != (TodoItem{Content: "Run tests", Status: TodoInProgress}) {
		t.Fatalf("got %+v", it)
	}
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(b) != `{"content":"Run tests","status":"in_progress"}` {
		t.Fatalf("Marshal = %s", b)
	}
}
