package compare

import (
	"encoding/json"
	"strings"
	"testing"
)

// def is one recorded tool definition.
type def struct {
	name, desc string
	params     map[string]any
}

// upstreamTools is a normalized transcript with one upstream request
// offering defs in order; nil defs is a request with no tools field.
func upstreamTools(t *testing.T, defs []def) map[string]any {
	t.Helper()
	req := map[string]any{"lane": "main", "status": 200}
	if defs != nil {
		var tools []any
		for _, d := range defs {
			m := map[string]any{"name": d.name}
			if d.desc != "" {
				m["description"] = d.desc
			}
			if d.params != nil {
				m["parameters"] = d.params
			}
			tools = append(tools, m)
		}
		req["tools"] = tools
	}
	raw, _ := json.Marshal(map[string]any{"upstream": map[string]any{"main": []any{req}}})
	return decodeTranscript(t, string(raw))
}

func names(ns ...string) []def {
	out := make([]def, len(ns))
	for i, n := range ns {
		out[i] = def{name: n}
	}
	return out
}

func TestPairTools(t *testing.T) {
	tests := []struct {
		name     string
		old, new []def
		want     []string
	}{
		{"same tools", names("B", "A"), names("B", "A"), nil},
		{"order is one leaf", names("B", "A", "C"), names("A", "B", "C"),
			[]string{`upstream/main[0] tools.order: old "B, A, C", new "A, B, C"`}},
		{"a missing tool is its own leaf and leaves the order alone", names("B", "X", "A"), names("B", "A"),
			[]string{`upstream/main[0] tools.defs.X: old {"name":"X"}, new <missing>`}},
		{"a changed definition", []def{{name: "A", desc: "one"}}, []def{{name: "A", desc: "two"}},
			[]string{`upstream/main[0] tools.defs.A.description: old "one", new "two"`}},
		{"no tools on one side", names("A"), nil,
			[]string{`upstream/main[0] tools.defs.A: old {"name":"A"}, new <missing>`}},
		{"no tools on either side", nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n := upstreamTools(t, tt.old), upstreamTools(t, tt.new)
			before := show(o) + show(n)
			po, pn := PairTools(o, n)
			if show(o)+show(n) != before {
				t.Fatal("PairTools changed its input")
			}
			assertDiffs(t, Transcripts(po, pn), tt.want)
		})
	}
}

func assertDiffs(t *testing.T, diffs []Diff, want []string) {
	t.Helper()
	if len(diffs) != len(want) {
		t.Fatalf("diffs:\n%s\nwant %q", Report(diffs), want)
	}
	for i, d := range diffs {
		if d.String() != want[i] {
			t.Errorf("diff %d = %s\nwant %s", i, d, want[i])
		}
	}
}

// Each known new-server difference sets back what it names and nothing that only
// looks like it: the second sample of each pair has the right shape and the
// wrong value, or the wrong surroundings.
func TestKnownNew(t *testing.T) {
	ask := func(params map[string]any) def { return def{name: "AskUserQuestion", params: params} }
	counted := map[string]any{"type": "object", "properties": map[string]any{
		"questions": map[string]any{"type": "array", "minItems": 1, "maxItems": 4}}}
	tests := []struct {
		name     string
		old, new []def
		marked   int
		want     []string
	}{
		{"an order change is reported", names("exec", "Read", "Ask"), names("Ask", "Read", "exec"), 0,
			[]string{`upstream/main[0] tools.order: old "exec, Read, Ask", new "Ask, Read, exec"`}},
		{"exec_command gone", names("exec_command", "Read"), names("Read"), 0,
			[]string{`upstream/main[0] tools.defs.exec_command: old {"name":"exec_command"}, new <missing>`}},
		{"the tools every run has, gone, are reported", names("TaskStop", "write_stdin", "AskUserQuestion"), nil, 0,
			[]string{`upstream/main[0] tools.defs.AskUserQuestion: old {"name":"AskUserQuestion"}, new <missing>`}},
		{"TaskStop gone without the shell group is reported", names("TaskStop", "AskUserQuestion"), names("AskUserQuestion"), 0,
			[]string{`upstream/main[0] tools.defs.TaskStop: old {"name":"TaskStop"}, new <missing>`}},
		{"question counts gone are reported", []def{ask(counted)}, []def{ask(map[string]any{"type": "object", "properties": map[string]any{
			"questions": map[string]any{"type": "array"}}})}, 0,
			[]string{`upstream/main[0] tools.defs.AskUserQuestion.parameters.properties.questions.maxItems: old 4, new <missing>`}},
		{"question count changed", []def{ask(counted)}, []def{ask(map[string]any{"type": "object", "properties": map[string]any{
			"questions": map[string]any{"type": "array", "minItems": 1, "maxItems": 5}}})}, 0,
			[]string{`upstream/main[0] tools.defs.AskUserQuestion.parameters.properties.questions.maxItems: old 4, new 5`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n := PairTools(upstreamTools(t, tt.old), upstreamTools(t, tt.new))
			o, n, marked := ApplyIntended(KnownNew, o, n)
			if len(marked) != tt.marked {
				t.Errorf("marked %d, want %d:\n%s", len(marked), tt.marked, KnownReport(marked))
			}
			assertDiffs(t, Transcripts(o, n), tt.want)
		})
	}
}

// activate_skill's schema is closed as every other tool's (D-sch-1), and
// only that.
func TestActivateSkillClosed(t *testing.T) {
	skill := func(params map[string]any) []def { return []def{{name: "activate_skill", params: params}} }
	open := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}
	closed := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"name": map[string]any{"type": "string"}}}
	for _, tt := range []struct {
		name   string
		new    map[string]any
		marked int
		want   []string
	}{
		{"closed", closed, 1, nil},
		{"open the other way", map[string]any{"type": "object", "additionalProperties": true, "properties": open["properties"]}, 0,
			[]string{`upstream/main[0] tools.defs.activate_skill.parameters.additionalProperties: old <missing>, new true`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o, n := PairTools(upstreamTools(t, skill(open)), upstreamTools(t, skill(tt.new)))
			o, n, marked := ApplyIntended(Registry, o, n)
			if len(marked) != tt.marked {
				t.Errorf("marked %d, want %d", len(marked), tt.marked)
			}
			assertDiffs(t, Transcripts(o, n), tt.want)
		})
	}
}

// Agent's schema is closed (D-sch-1) and its description lacks the old
// server's seeded common agent (D-agent-1); a description missing any
// other saved agent, or anything else, is still a difference.
func TestAgentDecided(t *testing.T) {
	const base = "Delegate a self-contained task."
	const seeded = "\n\nSaved agents (agent_id: name: description):\n- agent_common: common: Built-in debug agent with all available tools"
	open := map[string]any{"type": "object", "properties": map[string]any{"prompt": map[string]any{"type": "string"}}}
	closed := map[string]any{"type": "object", "additionalProperties": false, "properties": open["properties"]}
	agent := func(desc string, params map[string]any) []def {
		return []def{{name: "Agent", desc: desc, params: params}}
	}
	for _, tt := range []struct {
		name     string
		old, new []def
		marked   int
		want     []string
	}{
		{"closed, no seeded agent", agent(base+seeded, open), agent(base, closed), 2, nil},
		{"a saved agent of the user's missing", agent(base+"\n\nSaved agents (agent_id: name: description):\n- a1: mine: Mine", open),
			agent(base, open), 0, []string{`upstream/main[0] tools.defs.Agent.description: old "Delegate a self-contained task.\n\nSaved agents (agent_id: name: description):\n- a1: mine: Mine", new "Delegate a self-contained task."`}},
		{"the seeded agent and more text missing", agent(base+seeded, open), agent("Delegate.", open), 0,
			[]string{`upstream/main[0] tools.defs.Agent.description: old "Delegate a self-contained task.\n\nSaved agents (agent_id: name: description):\n- agent_common: common: Built-in debug agent with all available tools", new "Delegate."`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o, n := PairTools(upstreamTools(t, tt.old), upstreamTools(t, tt.new))
			o, n, marked := ApplyIntended(Registry, o, n)
			if len(marked) != tt.marked {
				t.Errorf("marked %d, want %d", len(marked), tt.marked)
			}
			assertDiffs(t, Transcripts(o, n), tt.want)
		})
	}
}

// The Edit description the new server had before it showed external changes is a
// difference again.
func TestEditDescriptionReported(t *testing.T) {
	o, n := PairTools(upstreamTools(t, []def{{name: "Edit", desc: "Then the result shows the external changes."}}),
		upstreamTools(t, []def{{name: "Edit", desc: "Then the result notes the external change (use Read to see it)."}}))
	o, n, marked := ApplyIntended(KnownNew, o, n)
	if len(marked) != 0 {
		t.Errorf("marked %d", len(marked))
	}
	assertDiffs(t, Transcripts(o, n), []string{`upstream/main[0] tools.defs.Edit.description: old "Then the result shows the external changes.", new "Then the result notes the external change (use Read to see it)."`})
}

func TestKnownReport(t *testing.T) {
	known := []Intended{{ID: "edit-desc", Decision: "v1-gaps/tools.md F:tools#1", Channel: "upstream/*",
		Path: "tools.defs.Edit.description", Same: textEdit("one", "two")}}
	o, n := PairTools(upstreamTools(t, []def{{name: "Edit", desc: "Then one."}}), upstreamTools(t, []def{{name: "Edit", desc: "Then two."}}))
	_, _, marked := ApplyIntended(known, o, n)
	got := KnownReport(marked)
	if !strings.HasPrefix(got, "known new-server difference (v1-gaps/tools.md F:tools#1 edit-desc)") || !strings.Contains(got, "upstream/main[0] tools.defs.Edit.description") {
		t.Errorf("report %q", got)
	}
	if KnownReport(nil) != "" {
		t.Error("an empty report is not empty")
	}
}

func TestKnownNewIDsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range append(append([]Intended(nil), Registry...), KnownNew...) {
		if seen[r.ID] || r.Decision == "" {
			t.Errorf("%s: duplicate id or no decision", r.ID)
		}
		seen[r.ID] = true
	}
}
