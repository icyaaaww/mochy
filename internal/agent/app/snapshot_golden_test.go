package app

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// TestSnapshotGolden pins the stored bytes of a run config snapshot and
// verifies that legacy v1 snapshots carrying frozen "skills" pins and
// "presets" still decode their skill names cleanly.
func TestSnapshotGolden(t *testing.T) {
	c := domain.RunConfig{
		Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Instructions: "i",
		Model: "m1", Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent, ToolGroups: []string{"fs"},
		SkillNames: []domain.SkillName{"pdf"},
	}
	const want = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],"skill_names":["pdf"]}`
	b, err := EncodeRunConfig(c)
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
