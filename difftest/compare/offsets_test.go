package compare

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mochyai/difftest/scenario"
)

func frame(offset, typ string) map[string]any {
	f := map[string]any{"event": map[string]any{"type": typ}}
	if offset != "" {
		f["offset"] = offset
	}
	return f
}

func streams(frames ...map[string]any) map[string]any {
	l := make([]any, len(frames))
	for i, f := range frames {
		l[i] = f
	}
	return map[string]any{"streams": map[string]any{"s": l}}
}

func TestRelational(t *testing.T) {
	old := streams(frame("", "RUN_STARTED"), frame("1000000000", "A"), frame("1000000000", "B"), frame("1000000001", "C"))
	tests := []struct {
		name string
		new  map[string]any
		want []string // "index path" per diff
	}{
		{"other id values, same sharing", streams(frame("", "RUN_STARTED"), frame("0", "A"), frame("0", "B"), frame("7", "C")), nil},
		{"missing frame", streams(frame("", "RUN_STARTED"), frame("0", "A"), frame("0", "B")), []string{"3 "}},
		{"extra frame", streams(frame("", "RUN_STARTED"), frame("0", "A"), frame("0", "B"), frame("7", "C"), frame("8", "D")), []string{"4 "}},
		{"a frame gains an id", streams(frame("1", "RUN_STARTED"), frame("1", "A"), frame("1", "B"), frame("2", "C")), []string{"0 offset"}},
		{"a frame loses its id", streams(frame("", "RUN_STARTED"), frame("0", "A"), frame("", "B"), frame("2", "C")), []string{"2 offset"}},
		{"one event per chunk", streams(frame("", "RUN_STARTED"), frame("0", "A"), frame("1", "B"), frame("2", "C")), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diffs := Relational(old, tt.new)
			var got []string
			for _, d := range diffs {
				got = append(got, fmt.Sprintf("%d %s", d.Index, d.Path))
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("diffs %v, want %v", diffs, tt.want)
			}
		})
	}
}

func started(resume, live string) map[string]any {
	return map[string]any{"event": map[string]any{"type": "RUN_STARTED", "resumeOffset": json.Number(resume), "liveOffset": json.Number(live)}}
}

func TestRelationalStartedOffsets(t *testing.T) {
	// Old: chunk 3 holds A and B, live ids 1e9+seq; resumed at A, live at C.
	old := streams(started("1000000003", "4"), frame("1000000003", "A"), frame("1000000003", "B"), frame("1000000004", "C"))
	tests := []struct {
		name string
		new  map[string]any
		want []string
	}{
		{"same frames by other ids", streams(started("2000000007", "9"), frame("2000000007", "A"), frame("2000000008", "B"), frame("2000000009", "C")), nil},
		{"replayed ids", streams(started("7", "9"), frame("7", "A"), frame("8", "B"), frame("9", "C")), nil},
		{"live offset at another frame", streams(started("7", "8"), frame("7", "A"), frame("8", "B"), frame("9", "C")), []string{"0 event.liveOffset"}},
		{"resume offset names no frame", streams(started("5", "9"), frame("7", "A"), frame("8", "B"), frame("9", "C")), []string{"0 event.resumeOffset"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, d := range Relational(old, tt.new) {
				got = append(got, fmt.Sprintf("%d %s", d.Index, d.Path))
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("diffs %v, want %v", got, tt.want)
			}
		})
	}
}

func sse(offset, typ string) scenario.SSEFrame {
	return scenario.SSEFrame{Offset: offset, Event: map[string]any{"type": typ}}
}

func replayEnd() scenario.SSEFrame {
	return scenario.SSEFrame{Event: map[string]any{"type": "CUSTOM", "name": "replay_end"}}
}

// The new server gives every event its own id, so StrictOffsets reports an id seen
// twice; the old system's chunk shares one id among its events, which
// Offsets accepts. Every other rule is the same in both.
func TestStrictOffsets(t *testing.T) {
	const events = "/v1/sessions/x/events"
	tests := []struct {
		name   string
		open   string
		frames []scenario.SSEFrame
		strict string // the rule only the strict check breaks, empty for none
	}{
		{"one id per event", "/v1/chat", []scenario.SSEFrame{sse("", "RUN_STARTED"), sse("5", "A"), sse("6", "B"), sse("7", "C"), sse("", "RUN_FINISHED")}, ""},
		{"an id shared by two events", "/v1/chat", []scenario.SSEFrame{sse("5", "A"), sse("5", "B"), sse("6", "C")}, "ids strictly increase"},
		{"the first id repeated", "/v1/chat", []scenario.SSEFrame{sse("5", "A"), sse("5", "B")}, "ids strictly increase"},
		{"a repeat after a replay", events + "?offset=5", []scenario.SSEFrame{sse("5", "A"), sse("6", "B"), replayEnd(), sse("6", "C")}, "ids strictly increase"},
		{"a replayed id equal to the live one before it", "/v1/chat", []scenario.SSEFrame{sse("1000000003", "A"), sse("3", "B")}, "ids strictly increase"},
		{"live then replayed numbering, each once", "/v1/chat", []scenario.SSEFrame{sse("1000000002", "A"), sse("3", "B"), sse("2000000005", "C")}, ""},
		{"a frame without an id between two ids", "/v1/chat", []scenario.SSEFrame{sse("5", "A"), sse("", "NOTE"), sse("6", "B")}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := scenario.Transcript{Streams: map[string][]scenario.SSEFrame{"s": tt.frames}, Opens: map[string]string{"s": tt.open}}
			if diffs := Offsets(tr); len(diffs) != 0 {
				t.Fatalf("the lax check reports %v", diffs)
			}
			diffs := StrictOffsets(tr)
			switch {
			case tt.strict == "" && len(diffs) != 0:
				t.Fatalf("unexpected %v", diffs)
			case tt.strict != "" && (len(diffs) != 1 || !strings.Contains(diffs[0].Path, tt.strict)):
				t.Fatalf("diffs %v, want one %q", diffs, tt.strict)
			}
		})
	}
}

// The rules both checks share are broken in both.
func TestStrictOffsetsKeepTheSharedRules(t *testing.T) {
	const events = "/v1/sessions/x/events"
	tests := []struct {
		name   string
		open   string
		frames []scenario.SSEFrame
		want   string
	}{
		{"lifecycle with an id", "/v1/chat", []scenario.SSEFrame{sse("1", "RUN_STARTED")}, "lifecycle event has no id"},
		{"decreasing ids", "/v1/chat", []scenario.SSEFrame{sse("6", "A"), sse("5", "B")}, "ids strictly increase"},
		{"id not a number", "/v1/chat", []scenario.SSEFrame{sse("x", "A")}, "id is a number"},
		{"resume before the offset", events + "?offset=5", []scenario.SSEFrame{sse("4", "A"), replayEnd()}, "first resumed id is at or after the requested offset"},
		{"resume without replay_end", events + "?from=round", []scenario.SSEFrame{sse("4", "A")}, "replay_end appears once"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := scenario.Transcript{Streams: map[string][]scenario.SSEFrame{"s": tt.frames}, Opens: map[string]string{"s": tt.open}}
			if diffs := StrictOffsets(tr); len(diffs) != 1 || !strings.Contains(diffs[0].Path, tt.want) {
				t.Fatalf("diffs %v, want one %q", diffs, tt.want)
			}
		})
	}
}

func TestOffsets(t *testing.T) {
	const events = "/v1/sessions/x/events"
	tests := []struct {
		name   string
		open   string
		frames []scenario.SSEFrame
		want   string // the broken rule, empty for none
	}{
		{"live stream", "/v1/chat", []scenario.SSEFrame{sse("", "RUN_STARTED"), sse("5", "A"), sse("5", "B"), sse("6", "C"), sse("", "RUN_FINISHED")}, ""},
		{"lifecycle with an id", "/v1/chat", []scenario.SSEFrame{sse("1", "RUN_STARTED"), sse("1", "A")}, "lifecycle event has no id"},
		{"decreasing ids", "/v1/chat", []scenario.SSEFrame{sse("6", "A"), sse("5", "B")}, "ids never decrease"},
		{"live then replayed numbering", "/v1/chat", []scenario.SSEFrame{sse("1000000002", "A"), sse("3", "B"), sse("2000000005", "C")}, ""},
		{"decreasing across numberings", "/v1/chat", []scenario.SSEFrame{sse("1000000004", "A"), sse("3", "B")}, "ids never decrease"},
		{"id not a number", "/v1/chat", []scenario.SSEFrame{sse("x", "A")}, "id is a number"},
		{"resume at the offset", events + "?offset=5", []scenario.SSEFrame{sse("", "RUN_STARTED"), sse("5", "A"), replayEnd(), sse("6", "B")}, ""},
		{"live offset resumed by a replayed id", events + "?offset=1000000005", []scenario.SSEFrame{sse("5", "A"), replayEnd()}, ""},
		{"resume before the offset", events + "?offset=5", []scenario.SSEFrame{sse("", "RUN_STARTED"), sse("4", "A"), replayEnd()}, "first resumed id is at or after the requested offset"},
		{"resume without replay_end", events + "?from=round", []scenario.SSEFrame{sse("", "RUN_STARTED"), sse("4", "A")}, "replay_end appears once"},
		{"two replay_ends", events + "?offset=1", []scenario.SSEFrame{sse("1", "A"), replayEnd(), replayEnd()}, "replay_end appears once"},
		{"empty resume", events + "?offset=7", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := scenario.Transcript{Streams: map[string][]scenario.SSEFrame{"s": tt.frames}, Opens: map[string]string{"s": tt.open}}
			diffs := Offsets(tr)
			switch {
			case tt.want == "" && len(diffs) != 0:
				t.Fatalf("unexpected %v", diffs)
			case tt.want != "" && (len(diffs) != 1 || !strings.Contains(diffs[0].Path, tt.want)):
				t.Fatalf("diffs %v, want one %q", diffs, tt.want)
			}
		})
	}
}
