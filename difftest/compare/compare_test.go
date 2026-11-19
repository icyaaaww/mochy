package compare

import "testing"

func stream(events ...map[string]any) map[string]any {
	frames := make([]any, len(events))
	for i, e := range events {
		frames[i] = map[string]any{"offset": "1", "event": e}
	}
	return map[string]any{"http": []any{map[string]any{"status": 200}}, "streams": map[string]any{"chat": frames}}
}

func ev(t, delta string) map[string]any { return map[string]any{"type": t, "delta": delta} }

func TestTranscripts(t *testing.T) {
	old := stream(ev("A", "x"), ev("B", "y"), ev("C", "z"))
	tests := []struct {
		name string
		new  map[string]any
		want []Diff
	}{
		{"same", stream(ev("A", "x"), ev("B", "y"), ev("C", "z")), nil},
		{"one changed frame", stream(ev("A", "x"), ev("B", "Y"), ev("C", "z")),
			[]Diff{{Channel: "streams/chat", Index: 1, Path: "event.delta", Old: `"y"`, New: `"Y"`}}},
		{"missing frame", stream(ev("A", "x"), ev("B", "y")),
			[]Diff{{Channel: "streams/chat", Index: 2, Old: `{"event":{"delta":"z","type":"C"},"offset":"1"}`, New: missing}}},
		{"extra frame", stream(ev("A", "x"), ev("B", "y"), ev("C", "z"), ev("D", "w")),
			[]Diff{{Channel: "streams/chat", Index: 3, Old: missing, New: `{"event":{"delta":"w","type":"D"},"offset":"1"}`}}},
	}
	for _, tt := range tests {
		got := Transcripts(old, tt.new)
		if len(got) != len(tt.want) {
			t.Errorf("%s: %d diffs %v, want %v", tt.name, len(got), got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: diff %+v, want %+v", tt.name, got[i], tt.want[i])
			}
		}
	}
}

func TestMissingChannelAndFieldAreReported(t *testing.T) {
	old := map[string]any{"http": []any{map[string]any{"status": 200, "body": map[string]any{"code": "x"}}},
		"upstream": map[string]any{"main": []any{map[string]any{"lane": "main"}}}}
	new := map[string]any{"http": []any{map[string]any{"status": 200, "body": map[string]any{}}}}
	got := Transcripts(old, new)
	want := []Diff{
		{Channel: "http", Index: 0, Path: "body.code", Old: `"x"`, New: missing},
		{Channel: "upstream/main", Index: 0, Old: `{"lane":"main"}`, New: missing},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("diffs %v, want %v", got, want)
	}
	if Report(nil) != "consistent" || Report(got) == "consistent" {
		t.Fatal("report")
	}
}
