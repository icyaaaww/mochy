package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

// A round's thinking time is an optional field of Node: stored as
// reasoning_ms when set and read back, absent when 0, and a node stored
// without it reads as 0. Optional fields are additive: a writer emits v1,
// which the previous release reads after a rollback, while a reader also
// accepts v2 written by the interim build.
func TestNodeReasoningMs(t *testing.T) {
	n := Node{ID: "n1", Role: RoleAssistant, Parts: Parts{Reasoning{Text: "t"}, Text{"ok"}}, ReasoningMs: 2300}
	raw, err := Encode(n)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw.Body), `"reasoning_ms":2300`) {
		t.Fatalf("stored %s", raw.Body)
	}
	back, err := Upcast(raw)
	if err != nil || back.(Node).ReasoningMs != 2300 {
		t.Fatalf("read %#v, %v", back, err)
	}
	n.ReasoningMs = 0
	raw, err = Encode(n)
	if err != nil || strings.Contains(string(raw.Body), "reasoning_ms") {
		t.Fatalf("stored %s, %v", raw.Body, err)
	}
	var old RawEntry
	if err := json.Unmarshal([]byte(`{"type":{"kind":"node","v":1},"body":{"id":"n2","role":"assistant","parts":[{"t":"text","text":"ok"}]}}`), &old); err != nil {
		t.Fatal(err)
	}
	if e, err := Upcast(old); err != nil || e.(Node).ReasoningMs != 0 {
		t.Fatalf("a node stored without it: %#v, %v", e, err)
	}
}

// A writer emits v1 so the previous release reads it after a rollback; a
// reader still accepts v2 written by the interim build.
func TestNodeVersionForRollback(t *testing.T) {
	n := Node{ID: "n1", Role: RoleAssistant, Parts: Parts{Text{"ok"}}, ReasoningMs: 2300}
	raw, err := Encode(n)
	if err != nil {
		t.Fatal(err)
	}
	if raw.Type.Version != 1 {
		t.Fatalf("wrote node v%d, want v1: the previous release rejects anything newer", raw.Type.Version)
	}
	raw.Type.Version = 2
	back, err := Upcast(raw)
	if err != nil || back.(Node).ReasoningMs != 2300 {
		t.Fatalf("read a v2 node as %#v, %v", back, err)
	}
}
