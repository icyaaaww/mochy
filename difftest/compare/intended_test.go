package compare

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeTranscript(t *testing.T, s string) map[string]any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

var protocolVersion = Intended{ID: "pv", Decision: "M43", Channel: "streams/*", Type: "RUN_STARTED",
	Path: "event.protocolVersion", Old: missing, New: `"1.0"`}

func TestIntended(t *testing.T) {
	const old = `{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1"}}]},
		"http":[{"step":"a","status":409}]}`
	tests := []struct {
		name       string
		registry   []Intended
		new        string
		wantDiffs  []string // Diff.String() of what is still reported
		wantMarked int      // intended differences applied
	}{
		{"registered difference is suppressed", []Intended{protocolVersion},
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1","protocolVersion":"1.0"}}]},"http":[{"step":"a","status":409}]}`,
			nil, 1},
		{"unregistered difference is reported", nil,
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1","protocolVersion":"1.0"}}]},"http":[{"step":"a","status":409}]}`,
			[]string{`streams/chat[0] event.protocolVersion: old <missing>, new "1.0"`}, 0},
		{"other value at a registered path is reported", []Intended{protocolVersion},
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1","protocolVersion":"2.0"}}]},"http":[{"step":"a","status":409}]}`,
			[]string{`streams/chat[0] event.protocolVersion: old <missing>, new "2.0"`}, 0},
		{"difference behind a registered one in the same frame is reported", []Intended{protocolVersion},
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r2","protocolVersion":"1.0"}}]},"http":[{"step":"a","status":409}]}`,
			[]string{`streams/chat[0] event.runId: old "r1", new "r2"`}, 1},
		{"other frame type is not matched", []Intended{{ID: "x", Decision: "M43", Channel: "streams/*", Type: "RUN_FINISHED",
			Path: "event.protocolVersion", Old: missing, New: `"1.0"`}},
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1","protocolVersion":"1.0"}}]},"http":[{"step":"a","status":409}]}`,
			[]string{`streams/chat[0] event.protocolVersion: old <missing>, new "1.0"`}, 0},
		{"status change on a matching channel", []Intended{{ID: "owner", Decision: "M39", Channel: "http", Path: "status", Old: "409", New: "404"}},
			`{"streams":{"chat":[{"event":{"type":"RUN_STARTED","runId":"r1"}}]},"http":[{"step":"a","status":404}]}`,
			nil, 1},
		{"frame missing in new is reported", []Intended{protocolVersion},
			`{"streams":{"chat":[]},"http":[{"step":"a","status":409}]}`,
			[]string{`streams/chat[0] : old {"event":{"runId":"r1","type":"RUN_STARTED"}}, new <missing>`}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n := decodeTranscript(t, old), decodeTranscript(t, tt.new)
			beforeOld, beforeNew := show(o), show(n)
			adjustedOld, adjusted, marked := ApplyIntended(tt.registry, o, n)
			if show(o) != beforeOld || show(n) != beforeNew {
				t.Fatal("ApplyIntended changed its input")
			}
			if len(marked) != tt.wantMarked {
				t.Errorf("marked %d (%v), want %d", len(marked), marked, tt.wantMarked)
			}
			diffs := Transcripts(adjustedOld, adjusted)
			if len(diffs) != len(tt.wantDiffs) {
				t.Fatalf("diffs:\n%s\nwant %q", Report(diffs), tt.wantDiffs)
			}
			for i, d := range diffs {
				if d.String() != tt.wantDiffs[i] {
					t.Errorf("diff %d = %s, want %s", i, d, tt.wantDiffs[i])
				}
			}
		})
	}
}

func TestIntendedReport(t *testing.T) {
	marked := []Applied{{Rule: protocolVersion, Channel: "streams/chat", Index: 0,
		Path: "event.protocolVersion", Old: missing, New: `"1.0"`}}
	got := IntendedReport(marked)
	want := `intended (M43 pv): streams/chat[0] event.protocolVersion: old <missing>, new "1.0"`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if IntendedReport(nil) != "" {
		t.Fatal("empty report is not empty")
	}
}

// The usage summary's owner id is registered only where the old system had
// none: an old user_id that was set, or a new one that is not an owner id,
// still differs. (Two owner ids are one id under the relational numbering.)
func TestUsageOwnerIDIsRegisteredForTheEmptyOldOne(t *testing.T) {
	summary := func(userID string) string {
		return `{"http":[{"step":"usage summary","status":200,"body":[{"user_id":` + userID + `,"model":"<id1>","calls":10}]}]}`
	}
	tests := []struct {
		name, old, new string
		wantMarked     int
		wantDiffs      []string
	}{
		{"an owner id where the old had none", `""`, `"<id2>"`, 1, nil},
		{"a name where the old had none", `""`, `"alice"`, 0, []string{`http[0] body[0].user_id: old "", new "alice"`}},
		{"an old name that was set", `"bob"`, `"<id2>"`, 0, []string{`http[0] body[0].user_id: old "bob", new "\u003cid2\u003e"`}},
		{"no change", `""`, `""`, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n, marked := ApplyIntended(Registry, decodeTranscript(t, summary(tt.old)), decodeTranscript(t, summary(tt.new)))
			if len(marked) != tt.wantMarked {
				t.Errorf("marked %d (%v), want %d", len(marked), marked, tt.wantMarked)
			}
			assertDiffs(t, Transcripts(o, n), tt.wantDiffs)
		})
	}
}

// The usage row's owner name is registered where the old system had none, to
// whatever name the machine's user has; a name the old system gave is not.
func TestUsageOwnerNameIsRegisteredForTheEmptyOldOne(t *testing.T) {
	summary := func(name string) string {
		return `{"http":[{"step":"usage summary","status":200,"body":[{"user_name":` + name + `,"calls":10}]}]}`
	}
	tests := []struct {
		name, old, new string
		wantMarked     int
		wantDiffs      []string
	}{
		{"a user name where the old had none", `""`, `"alice"`, 1, nil},
		{"another user name", `""`, `"ci-runner"`, 1, nil},
		{"still none", `""`, `""`, 0, nil},
		{"an old name that was set", `"bob"`, `"alice"`, 0, []string{`http[0] body[0].user_name: old "bob", new "alice"`}},
		{"a name that went", `"bob"`, `""`, 0, []string{`http[0] body[0].user_name: old "bob", new ""`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n, marked := ApplyIntended(Registry, decodeTranscript(t, summary(tt.old)), decodeTranscript(t, summary(tt.new)))
			if len(marked) != tt.wantMarked {
				t.Errorf("marked %d (%v), want %d", len(marked), marked, tt.wantMarked)
			}
			assertDiffs(t, Transcripts(o, n), tt.wantDiffs)
		})
	}
}

// preserved: true is registered on a round_discard that has none in the old
// recording, and only as true, on a CUSTOM frame's value.
func TestRoundDiscardPreservedFlag(t *testing.T) {
	discard := func(value string) string {
		return `{"streams":{"chat":[{"event":{"type":"CUSTOM","name":"round_discard","value":` + value + `}}]}}`
	}
	tests := []struct {
		name, old, new string
		wantMarked     int
		wantDiffs      []string
	}{
		{"the flag the old recording lacks", `{"message_id":"m"}`, `{"message_id":"m","preserved":true}`, 1, nil},
		{"false is not the flag", `{"message_id":"m"}`, `{"message_id":"m","preserved":false}`, 0,
			[]string{`streams/chat[0] event.value.preserved: old <missing>, new false`}},
		{"the flag on both", `{"message_id":"m","preserved":true}`, `{"message_id":"m","preserved":true}`, 0, nil},
		{"the flag gone", `{"message_id":"m","preserved":true}`, `{"message_id":"m"}`, 0,
			[]string{`streams/chat[0] event.value.preserved: old true, new <missing>`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n, marked := ApplyIntended(Registry, decodeTranscript(t, discard(tt.old)), decodeTranscript(t, discard(tt.new)))
			if len(marked) != tt.wantMarked {
				t.Errorf("marked %d (%v), want %d", len(marked), marked, tt.wantMarked)
			}
			assertDiffs(t, Transcripts(o, n), tt.wantDiffs)
		})
	}
}

func registryRule(t *testing.T, id string) Intended {
	t.Helper()
	for _, r := range Registry {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no registered rule %s", id)
	return Intended{}
}

func history(role, extra string) string {
	return `{"http":[{"step":"history","body":{"messages":[{"role":"` + role + `","extra":` + extra + `}]}}]}`
}

// A run's tool result has no uid in the new server (D-reh-5) and no eino id
// (M45), where the old one held both; it names its run instead. The same
// loss on an assistant message, or anything else the old result held, is
// still reported.
func TestToolResultNoUIDIsRegisteredForToolMessagesOnly(t *testing.T) {
	const ids = `{"_eino_msg_id":"<id2>","_message_uid":"<id3>"}`
	for _, tt := range []struct {
		name, role, old, new string
		wantDiffs            int
		wantMarked           int
	}{
		{"tool message", "tool", ids, `{"_reply_run":"<id4>"}`, 0, 3},
		{"assistant message", "assistant", ids, `{"_reply_run":"<id4>"}`, 1, 2},
		{"another key in a tool result", "tool", `{"_eino_msg_id":"<id2>","_message_uid":"<id3>","x":"y"}`, `{"_reply_run":"<id4>"}`, 1, 3},
		{"a tool result that keeps its uid", "tool", ids, `{"_message_uid":"<id3>"}`, 0, 1},
		{"a tool result with no extra at all", "tool", ids, `null`, 1, 0},
	} {
		doc := func(extra string) map[string]any {
			if extra == "null" {
				return decodeTranscript(t, `{"http":[{"step":"history","body":{"messages":[{"role":"`+tt.role+`"}]}}]}`)
			}
			return decodeTranscript(t, history(tt.role, extra))
		}
		o, n, applied := ApplyIntended(Registry, doc(tt.old), doc(tt.new))
		if diffs := Transcripts(o, n); len(diffs) != tt.wantDiffs || len(applied) != tt.wantMarked {
			t.Errorf("%s: %d differences, %d marked: %v", tt.name, len(diffs), len(applied), Report(Transcripts(o, n)))
		}
	}
}

// The new server leaves eino's invoke line out of a tool error; any other change to
// the text is reported.
func TestToolErrorInvokeLineIsRegistered(t *testing.T) {
	rule := []Intended{registryRule(t, "tool-error-invoke-line")}
	const prefixed = `{\"error\":\"[LocalFunc] failed to invoke tool, toolName=TaskStop, err=background task not found\"}`
	const bare = `{\"error\":\"background task not found\"}`
	body := func(text string) map[string]any {
		return decodeTranscript(t, `{"upstream":{"l":[{"messages":[{"role":"tool","text":"`+text+`"}]}]}}`)
	}
	o, n, applied := ApplyIntended(rule, body(prefixed), body(bare))
	if diffs := Transcripts(o, n); len(diffs) != 0 || len(applied) != 1 {
		t.Errorf("stripped line: %v, %d marked", Report(Transcripts(o, n)), len(applied))
	}
	o, n, applied = ApplyIntended(rule, body(prefixed), body(`{\"error\":\"background task not found: x\"}`))
	if diffs := Transcripts(o, n); len(diffs) != 1 || len(applied) != 0 {
		t.Errorf("another change: %v, %d marked", Report(Transcripts(o, n)), len(applied))
	}
}

func TestChatNoEveryRunToolsIntended(t *testing.T) {
	var rule []Intended
	for _, r := range Registry {
		if r.ID == "chat-no-every-run-tools" {
			rule = append(rule, r)
		}
	}
	if len(rule) != 1 {
		t.Fatalf("found %d chat-no-every-run-tools rules, want 1", len(rule))
	}
	o, n := PairTools(
		upstreamTools(t, []def{{name: "TaskStop"}, {name: "write_stdin"}, {name: "AskUserQuestion"}}),
		upstreamTools(t, nil),
	)
	o, n, applied := ApplyIntended(rule, o, n)
	if diffs := Transcripts(o, n); len(diffs) != 0 || len(applied) != 3 {
		t.Errorf("chat 3 tools omitted: diffs=%s applied=%d", Report(diffs), len(applied))
	}
	// Dropping TaskStop from a frame with other tools must still fail.
	o, n = PairTools(
		upstreamTools(t, []def{{name: "exec_command"}, {name: "TaskStop"}, {name: "write_stdin"}, {name: "AskUserQuestion"}}),
		upstreamTools(t, []def{{name: "exec_command"}, {name: "write_stdin"}, {name: "AskUserQuestion"}}),
	)
	o, n, applied = ApplyIntended(rule, o, n)
	if diffs := Transcripts(o, n); len(diffs) != 1 || len(applied) != 0 {
		t.Errorf("agent TaskStop dropped: diffs=%s applied=%d", Report(diffs), len(applied))
	}
}

func TestListElementRemoval(t *testing.T) {
	rule := []Intended{{
		ID: "drop-a", Decision: "test", Channel: "upstream/*",
		Path: "tools.defs.T.parameters.required.*", Old: `"a"`, New: missing,
	}}
	wrap := func(req ...any) map[string]any {
		raw, _ := json.Marshal(map[string]any{
			"upstream": map[string]any{
				"main": []any{map[string]any{
					"lane": "main",
					"tools": []any{map[string]any{
						"name":       "T",
						"parameters": map[string]any{"type": "object", "required": req},
					}},
				}},
			},
		})
		return decodeTranscript(t, string(raw))
	}

	// Single removed element shrinks old list from 3 to 2 and aligns cleanly.
	o, n := PairTools(wrap("a", "b", "c"), wrap("b", "c"))
	o, n, marked := ApplyIntended(rule, o, n)
	if diffs := Transcripts(o, n); len(diffs) != 0 || len(marked) != 1 {
		t.Fatalf("single removal: diffs=%s marked=%d", Report(diffs), len(marked))
	}

	// Only the first matching element is removed; a duplicate stays and is reported.
	o, n = PairTools(wrap("a", "a", "b"), wrap("b"))
	o, n, marked = ApplyIntended(rule, o, n)
	if diffs := Transcripts(o, n); len(diffs) == 0 || len(marked) != 1 {
		t.Fatalf("duplicate removal: diffs=%s marked=%d", Report(diffs), len(marked))
	}
}
