package domain

import (
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

func testRegistry(t *testing.T) *Registry[string] {
	t.Helper()
	r := NewRegistry[string]()
	add := func(name string, tr tool.Traits) {
		tr.Idempotent, tr.Yieldable = tool.Yes, tool.No
		if err := r.Register(name, name, tr, ToolShape{}); err != nil {
			t.Fatal(err)
		}
	}
	add("Write", tool.Traits{Group: "fs", Needs: tool.Needs{World: true}})
	add("Read", tool.Traits{Group: "fs", Needs: tool.Needs{World: true}})
	add("Search", tool.Traits{Group: "web", Needs: tool.Needs{Web: true}})
	add("Fetch", tool.Traits{Group: "web"})
	add("Todo", tool.Traits{Group: "todo", Modes: []string{"agent"}})
	add("Skill", tool.Traits{Group: GroupSkills})
	add("Cloud", tool.Traits{Group: "fs", Needs: tool.Needs{Files: true}})
	r.Freeze()
	return r
}

func names(s ToolSet[string]) []string {
	var out []string
	for _, e := range s.Entries() {
		out = append(out, string(e.Name))
	}
	return out
}

func TestAssemble(t *testing.T) {
	r := testRegistry(t)
	all := WorldCaps{FS: true, Process: true, Web: true, Files: true}
	for _, tc := range []struct {
		name string
		sel  tool.Selection
		caps WorldCaps
		want []string
	}{
		{"listed tools first, the rest by name", tool.Selection{Mode: "agent", Groups: []string{"web", "fs", "todo"}}, all,
			[]string{"Read", "Write", "Cloud", "Fetch", "Search", "Todo"}},
		{"no world drops world tools", tool.Selection{Groups: []string{"fs", "web"}}, WorldCaps{Web: true, Files: true},
			[]string{"Cloud", "Fetch", "Search"}},
		{"process-only world counts", tool.Selection{Groups: []string{"fs"}}, WorldCaps{Process: true},
			[]string{"Read", "Write"}},
		{"no web backend drops search", tool.Selection{Groups: []string{"web"}}, WorldCaps{}, []string{"Fetch"}},
		{"mode filters", tool.Selection{Mode: "chat", Groups: []string{"todo"}}, all, nil},
		{"skills by pins", tool.Selection{SkillPins: map[string]string{"s": "h"}}, all, []string{"Skill"}},
		{"skills group name alone", tool.Selection{Groups: []string{GroupSkills}}, all, nil},
		{"empty selection", tool.Selection{}, all, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := names(Assemble(r, tc.sel, tc.caps))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Assemble = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSelectIgnoresNeeds(t *testing.T) {
	r := testRegistry(t)
	got := names(Select(r, tool.Selection{Groups: []string{"fs"}}))
	if !slices.Equal(got, []string{"Read", "Write", "Cloud"}) {
		t.Fatalf("Select = %v", got)
	}
}

// The model sees the tools in the old system's order whatever order they
// were registered in or the selection names their groups in; a tool the
// order does not list comes after the listed ones, by name. The web group
// brings Read and Grep, after its own tools, when nothing else chose them.
func TestModelOrder(t *testing.T) {
	groups := map[string]string{
		"exec_command": "shell", "use_environment": "shell", "query_environments": "shell",
		"Read": "fs", "Edit": "fs", "Write": "fs", "Glob": "fs", "Grep": "fs", "TodoWrite": "todo",
		"WebSearch": "web", "WebFetch": "web", "activate_skill": GroupSkills,
		"TaskStop": "shell", "write_stdin": "shell", "AskUserQuestion": "interaction",
		"Zeta": "fs", "Alpha": "web",
	}
	want := []string{"exec_command", "use_environment", "query_environments",
		"Read", "Edit", "Write", "Glob", "Grep", "TodoWrite", "WebSearch", "WebFetch",
		"activate_skill", "TaskStop", "write_stdin", "AskUserQuestion", "Alpha", "Zeta"}
	sel := tool.Selection{Groups: []string{"interaction", "web", "runner"}, SkillPins: map[string]string{"pdf": "h"}}
	reversed := slices.Clone(want)
	slices.Reverse(reversed)
	for _, order := range [][]string{want, reversed} {
		r := NewRegistry[string]()
		for _, n := range order {
			every := n == "TaskStop" || n == "write_stdin" || n == "AskUserQuestion"
			tr := tool.Traits{Group: groups[n], Idempotent: tool.Yes, Yieldable: tool.No, Needs: tool.Needs{World: n == "Grep"}, EveryRun: every}
			if err := r.Register(n, n, tr, ToolShape{}); err != nil {
				t.Fatal(err)
			}
		}
		r.Freeze()
		set := Select(r, sel)
		if got := names(set); !slices.Equal(got, want) {
			t.Fatalf("registered %v: got %v, want %v", order, got, want)
		}
		for i, n := range want {
			if e, ok := set.Lookup(n); !ok || set.Entries()[i].Name != e.Name {
				t.Fatalf("Lookup(%q) = %v, %v; entry %d is %q", n, e.Name, ok, i, set.Entries()[i].Name)
			}
		}
		all := WorldCaps{FS: true, Process: true, Web: true, Files: true}
		for _, tc := range []struct {
			name string
			got  []string
			want []string
		}{
			{"web brings the readers", names(Select(r, tool.Selection{Groups: []string{"web", "interaction"}})),
				[]string{"WebSearch", "WebFetch", "Read", "Grep", "TaskStop", "write_stdin", "AskUserQuestion", "Alpha"}},
			{"fs keeps its readers in its place", names(Assemble(r, tool.Selection{Groups: []string{"web", "fs"}}, all)),
				[]string{"Read", "Edit", "Write", "Glob", "Grep", "WebSearch", "WebFetch", "TaskStop", "write_stdin", "AskUserQuestion", "Alpha", "Zeta"}},
			{"no web, no readers", names(Select(r, tool.Selection{Groups: []string{"interaction"}})),
				[]string{"TaskStop", "write_stdin", "AskUserQuestion"}},
			{"a brought reader keeps its needs", names(Assemble(r, tool.Selection{Groups: []string{"web"}}, WorldCaps{Web: true})),
				[]string{"WebSearch", "WebFetch", "Read", "TaskStop", "write_stdin", "AskUserQuestion", "Alpha"}},
		} {
			if !slices.Equal(tc.got, tc.want) {
				t.Fatalf("%s: %v, want %v", tc.name, tc.got, tc.want)
			}
		}
	}
}

// An EveryRun tool is in every set: chat mode, no groups, a group of its
// own not selected, a mode it does not list. It still needs what its Needs
// say before the model is shown it.
func TestEveryRun(t *testing.T) {
	r := NewRegistry[string]()
	for _, e := range []struct {
		name string
		tr   tool.Traits
	}{
		{"Read", tool.Traits{Group: "fs"}},
		{"Stop", tool.Traits{Group: "shell", EveryRun: true}},
		{"AgentOnly", tool.Traits{Group: "x", Modes: []string{"agent"}, EveryRun: true}},
		{"NeedsWorld", tool.Traits{Group: "x", Needs: tool.Needs{World: true}, EveryRun: true}},
	} {
		e.tr.Idempotent, e.tr.Yieldable = tool.Yes, tool.No
		if err := r.Register(e.name, e.name, e.tr, ToolShape{}); err != nil {
			t.Fatal(err)
		}
	}
	r.Freeze()
	every := []string{"AgentOnly", "NeedsWorld", "Stop"}
	for _, sel := range []tool.Selection{{}, {Mode: "chat"}, {Mode: "agent", Groups: []string{"web"}}} {
		if got := names(Select(r, sel)); !slices.Equal(got, every) {
			t.Errorf("Select(%+v) = %v, want %v", sel, got, every)
		}
	}
	if got := names(Select(r, tool.Selection{Mode: "agent", Groups: []string{"fs"}})); !slices.Equal(got, []string{"Read", "AgentOnly", "NeedsWorld", "Stop"}) {
		t.Errorf("with fs: %v", got)
	}
	if got := names(Assemble(r, tool.Selection{Mode: "chat"}, WorldCaps{})); !slices.Equal(got, []string{"AgentOnly", "Stop"}) {
		t.Errorf("Assemble without a world = %v", got)
	}
}

func TestRequireNeeds(t *testing.T) {
	for _, tc := range []struct {
		needs tool.Needs
		caps  WorldCaps
		want  error
	}{
		{tool.Needs{}, WorldCaps{}, nil},
		{tool.Needs{World: true}, WorldCaps{}, ErrNeedsWorld},
		{tool.Needs{World: true}, WorldCaps{FS: true}, nil},
		{tool.Needs{Web: true}, WorldCaps{FS: true}, ErrWebUnavailable},
		{tool.Needs{Files: true}, WorldCaps{}, ErrNeedsWorld},
	} {
		if err := RequireNeeds(tool.Traits{Needs: tc.needs}, tc.caps); !errors.Is(err, tc.want) || (err == nil) != (tc.want == nil) {
			t.Errorf("RequireNeeds(%+v, %+v) = %v, want %v", tc.needs, tc.caps, err, tc.want)
		}
	}
}

func TestAdmit(t *testing.T) {
	set := Assemble(testRegistry(t), tool.Selection{Groups: []string{"web"}}, WorldCaps{Web: true})
	for _, tc := range []struct {
		name, tool, args string
		want             error
	}{
		{"ok", "Fetch", `{"url":"x"}`, nil},
		{"empty object", "Fetch", `{}`, nil},
		{"not in set", "Read", `{}`, ErrToolNotInSet},
		{"unknown", "Nope", `{}`, ErrToolNotInSet},
		{"array", "Fetch", `[1]`, ErrInvalidArgs},
		{"null", "Fetch", `null`, ErrInvalidArgs},
		{"empty", "Fetch", ``, ErrInvalidArgs},
		{"broken", "Fetch", `{"a":`, ErrInvalidArgs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := Admit(set, tc.tool, tc.args)
			if !errors.Is(err, tc.want) || (err == nil) != (tc.want == nil) {
				t.Fatalf("Admit = %v, want %v", err, tc.want)
			}
			if err == nil && string(e.Name) != tc.tool {
				t.Fatalf("Admit entry %q", e.Name)
			}
		})
	}
}

// Row 15 (commits-2#11): blank arguments are {}, anything else is kept.
func TestCallArgs(t *testing.T) {
	for in, want := range map[string]string{"": "{}", " \n\t": "{}", `{"a":1}`: `{"a":1}`, `"ls"`: `"ls"`} {
		if got := CallArgs(in); got != want {
			t.Errorf("CallArgs(%q) = %q, want %q", in, got, want)
		}
	}
}
