//go:build darwin || linux

package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tools/domain"
)

func TestTodoWrite(t *testing.T) {
	e := generalEnv(t)
	ok := domain.TodoResultText
	for _, tc := range []struct {
		name, args string
		isError    bool
		want       string
	}{
		{"basic write", `{"todos":[{"content":"Implement feature","activeForm":"Implementing feature","status":"in_progress"},` +
			`{"content":"Write tests","activeForm":"Writing tests","status":"pending"}]}`, false, ok},
		{"all completed", `{"todos":[{"content":"Task A","activeForm":"Doing A","status":"completed"},` +
			`{"content":"Task B","activeForm":"Doing B","status":"completed"}]}`, false, ok},
		{"empty list", `{"todos":[]}`, false, ok},
		{"two in progress", `{"todos":[{"content":"a","activeForm":"A","status":"in_progress"},` +
			`{"content":"b","activeForm":"B","status":"in_progress"}]}`, false, ok},
		{"empty content", `{"todos":[{"content":"","activeForm":"Doing work","status":"pending"}]}`,
			true, "todo[0]: content cannot be empty"},
		{"blank active form", `{"todos":[{"content":"Do work","activeForm":" ","status":"pending"}]}`,
			true, "todo[0]: activeForm cannot be empty"},
		{"missing active form", `{"todos":[{"content":"Do work","status":"pending"}]}`,
			true, "activeForm cannot be empty"},
		{"invalid status", `{"todos":[{"content":"Do work","activeForm":"Doing work","status":"cancelled"}]}`,
			true, "invalid status"},
		{"broken json", `{"todos":`, true, "arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv := e.inv(domain.ToolTodoWrite, tc.args)
			inv.World = nil // TodoWrite needs no world
			o := e.exec(t, inv)
			wantText(t, o, tc.isError, tc.want)
			if !tc.isError && text(o) != ok {
				t.Fatalf("result = %q, want exactly %q", text(o), ok)
			}
		})
	}
}

// TestTodoResultMessage: the result carries no verification nudge.
func TestTodoResultMessage(t *testing.T) {
	if !strings.HasPrefix(domain.TodoResultText, "Todos have been modified successfully") ||
		strings.Contains(domain.TodoResultText, "verif") {
		t.Fatalf("result text = %q", domain.TodoResultText)
	}
}

// The model sees the old long description and {todos:[{content, status,
// activeForm}]}, all required, with no id.
func TestTodoWriteInfo(t *testing.T) {
	e := generalEnv(t)
	tools, _ := e.cat.Describe(allGroups)
	for _, tl := range tools {
		in, err := tl.Info(testCtx(t))
		if err != nil {
			t.Fatal(err)
		}
		if in.Name != domain.ToolTodoWrite {
			continue
		}
		if !strings.HasPrefix(in.Desc, "Use this tool to create and manage a structured task list") ||
			!strings.Contains(in.Desc, "## Task States and Management") ||
			!strings.HasSuffix(in.Desc, "ensures you complete all requirements successfully.\n") {
			t.Fatalf("description is not the old prompt: %.80q...", in.Desc)
		}
		js, err := in.ParamsOneOf.ToJSONSchema()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(js)
		var s struct {
			Required   []string
			Properties map[string]struct {
				Items struct {
					Required   []string
					Properties map[string]struct{ Enum []string }
				}
			}
		}
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		items := s.Properties["todos"].Items
		if strings.Join(s.Required, ",") != "todos" || len(items.Properties) != 3 || len(items.Required) != 3 {
			t.Fatalf("schema = %s", b)
		}
		for _, k := range []string{"content", "status", "activeForm"} {
			if _, ok := items.Properties[k]; !ok {
				t.Fatalf("schema lacks %s: %s", k, b)
			}
		}
		if got := strings.Join(items.Properties["status"].Enum, ","); got != "pending,in_progress,completed" {
			t.Fatalf("status enum = %s", got)
		}
		return
	}
	t.Fatal("TodoWrite not described")
}
