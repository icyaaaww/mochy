package agents

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// Old group names: runner stands for fs, shell and todo together; a native
// group without an old name, s3 among them, keeps its own; the client
// groups and the skill group are no switch; old names pass through.
func TestGroupNames(t *testing.T) {
	g := newGroupNames([]string{"fs", "interaction", "shell", "todo", "web"}, []string{"interaction"})
	for _, c := range []struct {
		in, want []string
	}{
		{[]string{"fs", "shell", "todo", "web", "interaction"}, []string{"runner", "web"}},
		{[]string{"runner"}, []string{"runner"}},
		{[]string{"s3"}, []string{"s3"}},
		{[]string{"fs"}, []string{"fs"}},
		{[]string{"shell"}, []string{"shell"}},
		{[]string{"skills", "interaction"}, nil},
		{nil, nil},
	} {
		if got := g.names(c.in); !slices.Equal(got, c.want) {
			t.Errorf("names(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := g.registry(); !slices.Equal(got, []string{"runner", "web"}) {
		t.Errorf("registry = %v", got)
	}
	for name, want := range map[string]bool{"runner": true, "web": true, "fs": true, "agent": false, "nope": false} {
		if g.known(name) != want {
			t.Errorf("known(%q) = %v", name, !want)
		}
	}
}

// The old thinking value (thinking.Parse): null, absent or "" unset, true
// high (the old switch), false off, any level word kept, auto and a user's
// ladder words included; out is the stored word, null for unset
// (Level.MarshalJSON).
func TestThinking(t *testing.T) {
	for raw, want := range map[string]kernel.ThinkingLevel{"": "", "null": "", `""`: "", "true": "high", "false": "off",
		`"low"`: "low", `"auto"`: "auto", `"minimal"`: "minimal", `"fast"`: "fast"} {
		if got, err := thinkingIn(json.RawMessage(raw)); err != nil || got != want {
			t.Errorf("thinkingIn(%s) = %q, %v", raw, got, err)
		}
	}
	for _, bad := range []string{`"High"`, `"very deep"`, "1", "[]"} {
		if _, err := thinkingIn(json.RawMessage(bad)); err == nil {
			t.Errorf("thinkingIn(%s) accepted", bad)
		}
	}
	for l, want := range map[kernel.ThinkingLevel]string{"": "null", "off": `"off"`, "low": `"low"`, "auto": `"auto"`} {
		b, err := json.Marshal(agentOut{Thinking: thinkingOut(l)})
		var got struct{ Thinking json.RawMessage }
		if err != nil || json.Unmarshal(b, &got) != nil || string(got.Thinking) != want {
			t.Errorf("out(%q) = %s, want %s", l, got.Thinking, want)
		}
	}
}
