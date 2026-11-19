//go:build darwin || linux

package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
	"github.com/mochyai/mochy/internal/tools/web"
)

func toolNames(t *testing.T, tools []toolrt.Tool) []string {
	t.Helper()
	var out []string
	for _, tl := range tools {
		info, err := tl.Info(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, info.Name)
	}
	return out
}

// searchMonth is the month WebSearch's description names in tests.
var searchMonth = time.Date(2026, time.June, 3, 0, 0, 0, 0, time.UTC)

func allTools(s web.Searcher) []toolrt.Tool {
	g := generalTools(app.GeneralDeps{})
	return append(g, app.NewWebTools(s, fakeFetcher{}, searchMonth)...)
}

// Without a World, the tools that need one are not in the tool set. The
// background tools are in every set, the shell group selected or not.
func TestAssembleToolSet(t *testing.T) {
	e := newEnv(t, allTools(fakeSearcher{}))
	withWorld := toolNames(t, e.cat.AssembleToolSet(allGroups, e.world))
	want := []string{"exec_command", "Read", "Edit", "Write", "Glob", "Grep",
		"TodoWrite", "WebSearch", "WebFetch", "TaskStop", "write_stdin"}
	if !slices.Equal(withWorld, want) {
		t.Fatalf("with a world: %v, want %v", withWorld, want)
	}
	noWorld := toolNames(t, e.cat.AssembleToolSet(allGroups, nil))
	want = []string{"Read", "TodoWrite", "WebSearch", "WebFetch", "TaskStop", "write_stdin"}
	if !slices.Equal(noWorld, want) {
		t.Fatalf("without a world: %v, want %v", noWorld, want)
	}
	onlyWeb := tool.Selection{Groups: []string{app.GroupWeb}}
	if got := toolNames(t, e.cat.AssembleToolSet(onlyWeb, e.world)); !slices.Equal(got, []string{"WebSearch", "WebFetch", "Read", "Grep", "TaskStop", "write_stdin"}) {
		t.Fatalf("web group: %v", got)
	}
	if got := toolNames(t, e.cat.AssembleToolSet(onlyWeb, nil)); !slices.Equal(got, []string{"WebSearch", "WebFetch", "Read", "TaskStop", "write_stdin"}) {
		t.Fatalf("web group without a world: %v", got)
	}
	noSearch := newEnv(t, allTools(nil))
	if got := toolNames(t, noSearch.cat.AssembleToolSet(allGroups, nil)); slices.Contains(got, "WebSearch") {
		t.Fatalf("WebSearch offered without a search backend: %v", got)
	}
}

func TestListTools(t *testing.T) {
	e := newEnv(t, allTools(fakeSearcher{}))
	list := e.cat.ListTools()
	if len(list) != 11 || list[0].Name != "Edit" {
		t.Fatalf("ListTools = %+v", list)
	}
	for _, l := range list {
		if l.Desc == "" || l.Group == "" {
			t.Errorf("tool %s lacks a description or group", l.Name)
		}
		if l.Name == app.ToolExecCommand && !l.Needs.World {
			t.Error("exec_command does not declare its world")
		}
	}
}

func TestExecuteAdmission(t *testing.T) {
	e := generalEnv(t)
	for _, tc := range []struct {
		name     string
		inv      func() toolrt.Invocation
		contains string
	}{
		{"not selected", func() toolrt.Invocation {
			inv := e.inv(app.ToolExecCommand, execArgs("true"))
			inv.Selection = tool.Selection{Groups: []string{app.GroupFS}}
			return inv
		}, domain.ErrToolNotInSet.Error()},
		{"unknown", func() toolrt.Invocation { return e.inv("Nope", `{}`) }, domain.ErrToolNotInSet.Error()},
		{"args not an object", func() toolrt.Invocation { return e.inv(app.ToolExecCommand, `"ls"`) }, domain.ErrInvalidArgs.Error()},
		{"no world", func() toolrt.Invocation {
			inv := e.inv(app.ToolWriteFile, `{"file_path":"a","content":"b"}`)
			inv.World = nil
			return inv
		}, domain.ErrNeedsWorld.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) { wantText(t, e.exec(t, tc.inv()), true, tc.contains) })
	}
}

type named struct {
	toolrt.Tool
	name   string
	traits tool.Traits
}

func (n named) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: n.name}, nil
}
func (n named) Traits() tool.Traits { return n.traits }

// namedIntent only encodes an intent: none of its calls can go to the
// background.
type namedIntent struct{ named }

func (namedIntent) Intent(context.Context, toolrt.Scope, string) (tool.Deferred, error) {
	return tool.Deferred{}, nil
}

func TestRegisterToolsErrors(t *testing.T) {
	ok := tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, Group: "g"}
	yieldable := tool.Traits{Idempotent: tool.Yes, Yieldable: tool.Yes, Group: "g"}
	for _, tc := range []struct {
		name  string
		tools []toolrt.Tool
		want  error
	}{
		{"duplicate", []toolrt.Tool{named{name: "A", traits: ok}, named{name: "A", traits: ok}}, domain.ErrDuplicateTool},
		{"bad name", []toolrt.Tool{named{name: "a-b", traits: ok}}, domain.ErrInvalidToolName},
		{"traits undeclared", []toolrt.Tool{named{name: "A"}}, domain.ErrTraitsUndeclared},
		{"yieldable intent", []toolrt.Tool{namedIntent{named{name: "A", traits: yieldable}}}, domain.ErrToolShape},
		{"general twice", append(generalTools(app.GeneralDeps{}), generalTools(app.GeneralDeps{})...), domain.ErrDuplicateTool},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := app.RegisterTools(context.Background(), app.Deps{Clock: wallClock{}}, tc.tools)
			if !errors.Is(err, tc.want) {
				t.Fatalf("RegisterTools = %v, want %v", err, tc.want)
			}
		})
	}
}
