//go:build darwin || linux

package app_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// Describe ignores the world: tools needing one are described too, and
// repeated calls give the same order. The background tools are in every
// set, whatever the groups.
func TestDescribe(t *testing.T) {
	e := newEnv(t, allTools(fakeSearcher{}))
	want := []string{"exec_command", "Read", "Edit", "Write", "Glob", "Grep",
		"TodoWrite", "WebSearch", "WebFetch", "TaskStop", "write_stdin"}
	background := []string{"TaskStop", "write_stdin"}
	for _, tc := range []struct {
		name string
		sel  tool.Selection
		want []string
	}{
		{"all groups", allGroups, want},
		{"web only", tool.Selection{Groups: []string{app.GroupWeb}}, []string{"WebSearch", "WebFetch", "Read", "Grep", "TaskStop", "write_stdin"}},
		{"no match", tool.Selection{Groups: []string{"nothing"}}, background},
		{"empty", tool.Selection{}, background},
		{"chat", tool.Selection{Mode: "chat"}, background},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 3 {
				tools, traits := e.cat.Describe(tc.sel)
				got := toolNames(t, tools)
				if !slices.Equal(got, tc.want) {
					t.Fatalf("Describe = %v, want %v", got, tc.want)
				}
				if len(traits) != len(got) {
					t.Fatalf("traits for %d tools, want %d", len(traits), len(got))
				}
				for _, n := range got {
					if _, ok := traits[n]; !ok {
						t.Fatalf("no traits for %s", n)
					}
				}
			}
		})
	}
	_, traits := e.cat.Describe(allGroups)
	if s := traits[app.ToolExecCommand]; !s.Needs.World || s.Group != app.GroupShell || !s.NoSpill {
		t.Fatalf("exec_command traits = %+v", s)
	}
	if s := traits[app.ToolEditFile]; !s.Needs.World || s.Group != app.GroupFS || s.Idempotent != tool.No || s.Yieldable != tool.No {
		t.Fatalf("Edit traits = %+v", s)
	}
	if s := traits[app.ToolWriteStdin]; s.Needs.World || s.Idempotent != tool.No || !s.NoSpill {
		t.Fatalf("write_stdin traits = %+v", s)
	}
	for name, tr := range traits {
		wantIdem := tool.Yes
		if name == app.ToolEditFile || name == app.ToolWriteStdin {
			wantIdem = tool.No
		}
		if tr.Idempotent != wantIdem {
			t.Fatalf("%s Idempotent = %v, want %v", name, tr.Idempotent, wantIdem)
		}
	}

	withEnv := newEnv(t, append(allTools(fakeSearcher{}), app.EnvTools(app.EnvDeps{})...))
	_, envTraits := withEnv.cat.Describe(tool.Selection{Mode: "agent", Groups: []string{app.GroupShell}})
	if s := envTraits["use_environment"]; s.Idempotent != tool.No || s.Yieldable != tool.No || s.Group != app.GroupShell || s.Defers != tool.DeferQuestion {
		t.Fatalf("use_environment traits = %+v", s)
	}
	if s := envTraits["query_environments"]; s.Idempotent != tool.Yes || s.Yieldable != tool.No || s.Group != app.GroupShell {
		t.Fatalf("query_environments traits = %+v", s)
	}
}

func TestKnownGroups(t *testing.T) {
	e := newEnv(t, allTools(fakeSearcher{}))
	for _, tc := range []struct {
		name    string
		groups  []string
		unknown bool
	}{
		{"none", nil, false},
		{"registered", []string{app.GroupFS, app.GroupShell, app.GroupTodo, app.GroupWeb}, false},
		{"unknown", []string{app.GroupFS, "nope"}, true},
		{"empty name", []string{""}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := e.cat.KnownGroups(tc.groups)
			if got := errors.Is(err, domain.ErrUnknownToolGroup); got != tc.unknown || (err != nil) != tc.unknown {
				t.Fatalf("KnownGroups(%v) = %v", tc.groups, err)
			}
		})
	}
}
