package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestSerializeEvidenceDigestFoldsToolsAndNotices(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	items := []Evidence{
		{
			Item: map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": "Check server status."}}},
			Seq:  2, At: t0, tier: humanTier,
		},
		{
			Item: map[string]any{"type": "function_call", "name": "Shell", "call_id": "c1", "arguments": `{"cmd":"uptime"}`},
			Seq:  3, At: t0.Add(time.Second), tier: toolTier,
		},
		{
			Item: map[string]any{
				"type": "function_call_output", "name": "Shell", "call_id": "c1",
				"output":  "SECRET_TOOL_OUTPUT_LINE",
				"sources": []wire.SourceID{"exec:1"},
			},
			Seq: 4, At: t0.Add(2 * time.Second), tier: toolTier,
		},
		{
			Item: map[string]any{"type": "message", "role": "user", "author": "", "content": []map[string]string{{"type": "input_text", "text": "notice-a"}}},
			Seq:  5, At: t0.Add(3 * time.Second), tier: otherAgentTier,
		},
		{
			Item: map[string]any{"type": "message", "role": "user", "author": "", "content": []map[string]string{{"type": "input_text", "text": "notice-b"}}},
			Seq:  6, At: t0.Add(4 * time.Second), tier: otherAgentTier,
		},
		{
			Item: map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Server is healthy."}}},
			Seq:  7, At: t0.Add(5 * time.Second), tier: finalTier,
		},
	}

	got := SerializeEvidenceDigest(items, 4000, nil)
	for _, want := range []string{
		"Check server status.",
		"Server is healthy.",
		"[tool] (seq=3, at=2026-12-07T10:00:01Z) call Shell",
		"[tool] (seq=4, at=2026-12-07T10:00:02Z, sources=exec:1) result Shell",
		"[other agent] (seq=5..6, at=2026-12-07T10:00:03Z) 2 notices folded",
		"use ReadSession to inspect",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("digest missing %q:\n%s", want, got)
		}
	}
	for _, foldedOut := range []string{"SECRET_TOOL_OUTPUT_LINE", "notice-a", "notice-b"} {
		if strings.Contains(got, foldedOut) {
			t.Fatalf("digest should have folded %q:\n%s", foldedOut, got)
		}
	}
	if est := EstimateEvidenceDigestTokens(items, nil); est <= 0 || est >= EstimateEvidenceTokens(items)+50 {
		t.Fatalf("EstimateEvidenceDigestTokens = %d, full = %d", est, EstimateEvidenceTokens(items))
	}
}

func TestSerializeEvidenceDigestKeepsHumanAskReplyUnfolded(t *testing.T) {
	askNode := wire.Node{
		ID:    "a1",
		Role:  wire.RoleAssistant,
		Parts: wire.Parts{wire.ToolCall{CallID: "ask-1", Name: "AskUserQuestion", Args: `{"question":"Tabs or spaces?"}`}},
	}
	ansNode := wire.Node{
		ID:      "t1",
		Role:    wire.RoleTool,
		Display: json.RawMessage(`{"ask_user_question":{"status":"answered","answers":[{"selected":["Tabs"]}]}}`),
		Parts:   wire.Parts{wire.ToolResult{CallID: "ask-1", Name: "AskUserQuestion", Content: `{"answers":{"q1":{"answers":["Tabs"]}}}`}},
	}
	var items []Evidence
	for _, ev := range MessageEvidence(askNode) {
		ev.Seq = 2
		items = append(items, ev)
	}
	for _, ev := range MessageEvidence(ansNode) {
		ev.Seq = 3
		items = append(items, ev)
	}

	got := SerializeEvidenceDigest(items, 4000, nil)
	if !strings.Contains(got, "Assistant question:") || !strings.Contains(got, "Tabs") {
		t.Fatalf("human reply to AskUserQuestion was folded:\n%s", got)
	}
}

func TestSerializeEvidenceDigestEnforcesCJKTokenBudget(t *testing.T) {
	items := []Evidence{
		{
			Item: map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": strings.Repeat("中文记忆测试内容", 400)}}},
			Seq:  kernel.Seq(2), tier: humanTier,
		},
	}
	const limit = 300
	got := SerializeEvidenceDigest(items, limit, nil)
	if tok := EstimateTokens(got); tok > limit {
		t.Fatalf("CJK digest tokens = %d > limit %d", tok, limit)
	}
}
