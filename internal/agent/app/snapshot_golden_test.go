package app

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// TestSnapshotGolden pins the stored bytes of a run config snapshot. The
// Presets keep the tags of tool.Preset, declared outside this context, so
// a tag change there fails here instead of changing stored snapshots.
func TestSnapshotGolden(t *testing.T) {
	c := domain.RunConfig{
		Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Instructions: "i",
		Model: "m1", Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent, ToolGroups: []string{"fs"},
		Skills:  []domain.SkillPin{{Name: "pdf", Description: "d", Source: domain.SourceUser, Hash: "abc"}},
		Presets: []tool.Preset{{ID: "p2", Name: "Reviewer", Description: "reviews"}},
	}
	const want = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],` +
		`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc"}],` +
		`"presets":[{"id":"p2","name":"Reviewer","description":"reviews"}]}`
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
}
