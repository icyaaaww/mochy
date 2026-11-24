package app

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// TestSnapshotGolden pins the stored bytes of a run config snapshot: the
// skill names, and next to them the "skills" pins an older server reads,
// every field under that server's name. Legacy v1 snapshots carrying only
// pins and "presets" still decode their skill names cleanly.
func TestSnapshotGolden(t *testing.T) {
	c := domain.RunConfig{
		Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Instructions: "i",
		Model: "m1", Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent, ToolGroups: []string{"fs"},
		SkillNames: []domain.SkillName{"pdf"},
	}
	catalog := []domain.Skill{
		{Name: "pdf", Description: "d", Source: domain.SourceUser, Hash: "abc",
			AllowedTools: "Read Bash(git:*)", NoModelInvocation: true, Body: "b"},
		{Name: "sql", Description: "unselected", Source: domain.SourceGlobal, Hash: "def"},
	}
	const want = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],"skill_names":["pdf"],` +
		`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc",` +
		`"allowed_tools":"Read Bash(git:*)","no_model_invocation":true,"body":"b"}]}`
	b, err := EncodeRunConfig(c, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("snapshot =\n%s\nwant\n%s", b, want)
	}
	got, err := DecodeRunConfig([]byte(want))
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("decode golden = %+v %v, want %+v", got, err, c)
	}

	const legacy = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],` +
		`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc"}],` +
		`"presets":[{"id":"p2","name":"Reviewer","description":"reviews"}]}`
	fromLegacy, err := DecodeRunConfig([]byte(legacy))
	if err != nil || !reflect.DeepEqual(fromLegacy, c) {
		t.Fatalf("decode legacy = %+v %v, want %+v", fromLegacy, err, c)
	}
}

// The skill names are the selection; pins written beside them for an
// older server are not read back.
func TestSnapshotSkillNamesWinOverPins(t *testing.T) {
	const both = `{"v":1,"source":{"kind":"","id":"","version":0},"model":"m1","thinking":"","mode":"agent",` +
		`"skill_names":["pdf"],"skills":[{"name":"sql","description":"d","source":"global","hash":"abc"}]}`
	got, err := DecodeRunConfig([]byte(both))
	if err != nil || !reflect.DeepEqual(got.SkillNames, []domain.SkillName{"pdf"}) {
		t.Fatalf("decode = %+v %v, want skill names [pdf]", got, err)
	}
}

// olderPin is a skill pin as an older server decodes it from a snapshot;
// it refuses a pin with no hash or with a source other than global or user,
// and serves a pin's body as the skill's instructions.
type olderPin struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Hash        string `json:"hash"`
	NoModel     bool   `json:"no_model_invocation"`
	Body        string `json:"body"`
}

// A run admitted with selected skills carries, for an older server, a pin
// of each as admission read it: user shadowing global, with its hash,
// description and body.
func TestAdmissionPinsSelectedSkillsForOlderServers(t *testing.T) {
	e := newEnv()
	resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"sql", "pdf"}}
	r, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Skills []olderPin `json:"skills"`
	}
	if err := json.Unmarshal(r.Snapshot, &w); err != nil {
		t.Fatal(err)
	}
	pins := map[string]olderPin{}
	for _, p := range w.Skills {
		pins[p.Name] = p
	}
	for _, c := range []struct {
		name    domain.SkillName
		src     domain.SkillSource
		content string
	}{
		{"pdf", domain.SourceUser, e.user["alice"]["pdf"]},
		{"sql", domain.SourceGlobal, e.global["sql"]},
	} {
		s, err := ParseSkill(c.src, []byte(c.content))
		if err != nil {
			t.Fatal(err)
		}
		want := olderPin{Name: string(c.name), Description: s.Description, Source: string(c.src), Hash: string(s.Hash), Body: s.Body}
		if got := pins[string(c.name)]; got != want || got.Hash == "" {
			t.Errorf("pin %s = %+v, want %+v", c.name, got, want)
		}
	}
	if len(w.Skills) != 2 {
		t.Errorf("pins = %+v, want one per selected skill", w.Skills)
	}

	none := domain.Spec{Mode: domain.ModeAgent, Model: "m1"}
	r, err = resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &none}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(r.Snapshot, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["skills"]; ok {
		t.Errorf("snapshot without skills = %s, want no pins", r.Snapshot)
	}
}
