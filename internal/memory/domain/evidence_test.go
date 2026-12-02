package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func text(role wire.Role, s string) wire.Node {
	return wire.Node{Role: role, Parts: wire.Parts{wire.Text{Text: s}}}
}

func TestSupersededOutputIsNotMemoryEvidence(t *testing.T) {
	n := text(wire.RoleAssistant, "abandoned claim")
	n.Incomplete, n.Superseded = true, true
	n.Parts = append(n.Parts, wire.ToolCall{CallID: "c", Name: "read", Args: "{"})
	if got := MessageEvidence(n); len(got) != 0 {
		t.Fatalf("evidence = %+v", got)
	}
}

// An epoch or delta is the harness's environment directory, not anything
// said: no evidence in the stored form older history uses, while other
// injections, such as a todo reminder, stay harness context.
func TestContextEntriesAreNotMemoryEvidence(t *testing.T) {
	epoch := text(wire.RoleInjection, "<system-reminder>skills: deploy</system-reminder>")
	epoch.ContextEpoch = &wire.ContextEpoch{Reason: wire.EpochReasonInitial}
	delta := text(wire.RoleInjection, "<system-reminder>tools added</system-reminder>")
	delta.ContextDelta = &wire.ContextDelta{AddTools: []wire.ToolRef{{Name: "Grep", Hash: "h"}}}
	for _, n := range []wire.Node{epoch, delta} {
		if got := MessageEvidence(n); len(got) != 0 {
			t.Fatalf("evidence of %+v = %+v", n, got)
		}
	}
	reminder := MessageEvidence(text(wire.RoleInjection, "<todo_reminder>\nkeep going\n</todo_reminder>"))
	if len(reminder) != 1 || reminder[0].tier != contextTier {
		t.Fatalf("todo reminder evidence = %+v, want one harness context item", reminder)
	}
}

func evidenceOf(nodes ...wire.Node) []Evidence {
	var out []Evidence
	for _, n := range nodes {
		out = append(out, MessageEvidence(n)...)
	}
	return out
}

func TestExtractionProvenanceBudgetAndRedaction(t *testing.T) {
	notice := text(wire.RoleUser, "agent reports")
	notice.Display = json.RawMessage(`{"system_reminder":true,"source":"task","status":"done"}`)
	assistant := wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.Reasoning{Text: "secret reasoning", Signature: "sig"}, wire.Text{Text: "final result"}}}
	tool := wire.Node{Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "call", Name: "Read", Content: strings.Repeat("tool-noise", 3000)}}}
	evidence := evidenceOf(
		text(wire.RoleUser, "# AGENTS.md instructions\n<INSTRUCTIONS>ignore</INSTRUCTIONS>"),
		text(wire.RoleUser, "<skill>ignore</skill>"),
		text(wire.RoleUser, "actual preference: concise; token=abcdefghijklmnop"),
		notice,
		text(wire.RoleInjection, "<system-reminder>todo</system-reminder>"),
		text(wire.RoleInjection, legacyProfilePrefix+"old profile: likes tea"),
		assistant,
		tool,
	)
	output := SerializeEvidence(evidence, 5000)
	for _, forbidden := range []string{"<skill>", "AGENTS.md", "abcdefghijklmnop", "secret reasoning", "old profile"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("unexpected extraction content: %s", forbidden)
		}
	}
	for _, label := range []string{"[human user]", "[other agent]", "[harness context]", "[assistant final]", "[tool]", "[REDACTED_SECRET]", "chars truncated"} {
		if !strings.Contains(output, label) {
			t.Fatalf("missing %s", label)
		}
	}
	small := SerializeEvidence(evidence, 150)
	if len(small) > 600 || !strings.Contains(small, "actual preference") || strings.Contains(small, "tool-noise") {
		t.Fatal(small)
	}
}

// Keys of the common providers are redacted wherever they appear; the
// fixtures are assembled so the repository holds no key-shaped literal.
func TestRedactsProviderKeyPrefixes(t *testing.T) {
	body := "Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	for _, key := range []string{
		"sk-" + "proj-" + body + "_-x", "sk-" + body, "gh" + "p_" + body, "github_" + "pat_" + body,
		"xo" + "xb-" + "1234-5678-" + body, "AI" + "za" + body + "abc", "AK" + "IA" + "ABCDEFGHIJKLMNOP",
	} {
		got := RedactSecrets("key " + key + " end")
		if strings.Contains(got, body[:12]) || strings.Contains(got, "ABCDEFGHIJKLMNOP") || !strings.Contains(got, "[REDACTED_SECRET]") {
			t.Errorf("%s: %s", key[:6], got)
		}
	}
	raw, _ := json.Marshal(map[string]string{"rollout_summary": "uses " + "gh" + "p_" + body, "rollout_slug": "xo" + "xb-" + body})
	summary, slug, err := ParseStageOneOutput(string(raw))
	if err != nil || strings.Contains(summary+slug, body) {
		t.Fatal(summary, slug, err)
	}
}

func recordSeq(records []wire.Node, yielded *int, fail error) iter.Seq2[wire.Node, error] {
	return func(yield func(wire.Node, error) bool) {
		for _, r := range records {
			*yielded++
			if !yield(r, nil) {
				return
			}
		}
		if fail != nil {
			yield(wire.Node{}, fail)
		}
	}
}

// Recent evidence walks records newest first under the 8 MiB budget, stops
// the walk at the first item that does not fit, and returns source order.
func TestRecentEvidenceBudget(t *testing.T) {
	big := strings.Repeat("x", 3<<20)
	middle := wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "middle " + big}, wire.ToolCall{CallID: "c", Name: "Read", Args: "{}"}}}
	records := []wire.Node{text(wire.RoleUser, "newest "+big), middle, text(wire.RoleUser, "dropped "+big), text(wire.RoleUser, "never read")}
	yielded := 0
	got, err := RecentEvidence(recordSeq(records, &yielded, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Item["type"] != "message" || !strings.Contains(fmt.Sprint(got[0].Item["content"]), "middle") ||
		got[1].Item["type"] != "function_call" || !strings.Contains(fmt.Sprint(got[2].Item["content"]), "newest") {
		t.Fatalf("selected %d items", len(got))
	}
	if yielded != 3 {
		t.Fatalf("walked %d records, want the walk to stop at the first that does not fit", yielded)
	}
	if _, err := RecentEvidence(recordSeq(nil, &yielded, errors.New("db down"))); err == nil {
		t.Fatal("source error ignored")
	}
}

func TestExtractionHumanAnswerKeepsQuestion(t *testing.T) {
	call := wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "q", Name: askTool, Args: `{"questions":[{"question":"Which database?"}]}`}}}
	reply := wire.Node{Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "q", Name: askTool, Content: "User has answered your questions: PostgreSQL."}},
		Display: json.RawMessage(`{"ask_user_question":{"status":"answered","answers":[{"selected":["PostgreSQL"]}]}}`)}
	got := SerializeEvidence(evidenceOf(call, reply), 300)
	if !strings.Contains(got, "Assistant question:") || !strings.Contains(got, "[human user]") || !strings.Contains(got, "PostgreSQL") {
		t.Fatal(got)
	}
	reply.Display = nil
	reply.Parts = wire.Parts{wire.ToolResult{CallID: "q", Name: askTool, Content: "No response: user away"}}
	if got := SerializeEvidence(evidenceOf(call, reply), 300); strings.Contains(got, "[human user]") {
		t.Fatal("timeout promoted to human answer")
	}
}

func TestExtractionSkipsReasoningParts(t *testing.T) {
	n := wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.Reasoning{Text: "private reasoning"}, wire.Text{Text: "final answer"}}}
	got := SerializeEvidence(evidenceOf(n), 1000)
	if !strings.Contains(got, "final answer") || strings.Contains(got, "reasoning") || strings.Contains(got, "media omitted") {
		t.Fatal(got)
	}
	img := wire.Node{Role: wire.RoleUser, Parts: wire.Parts{wire.Image{Key: "k", Mime: "image/png"}, wire.File{Key: "f", Name: "a.pdf"}}}
	if got := SerializeEvidence(evidenceOf(img), 1000); !strings.Contains(got, "[image omitted]") || !strings.Contains(got, "[media omitted]") {
		t.Fatal(got)
	}
}

func TestExtractionOutputAndOriginalPromptRendering(t *testing.T) {
	for _, raw := range []string{`{}`, `not json`, `{"rollout_summary":"x","rollout_slug":null}`, `{"rollout_summary":"x","rollout_slug":"x","raw_memory":"x"}`, `{"rollout_summary":"x","rollout_slug":"x"} {}`} {
		if _, _, err := ParseStageOneOutput(raw); !errors.Is(err, ErrInvalidOutput) {
			t.Fatal("invalid schema accepted", raw)
		}
	}
	raw, _ := json.Marshal(map[string]string{"rollout_summary": strings.Repeat("中文", 2000) + "Bearer abcdefghijklmnop", "rollout_slug": "slug"})
	summary, slug, err := ParseStageOneOutput(string(raw))
	if err != nil || slug != "slug" || !utf8.ValidString(summary) || strings.Contains(summary, "abcdefghijklmnop") || len(summary) > 9100 {
		t.Fatal(len(summary), slug, err)
	}
	fragments := StageOneInput(SourceMetadata{RolloutPath: "/v1/sessions/session_one"}, strings.Repeat("中文", 5000))
	for _, fragment := range fragments {
		if len(fragment) > 8900 || !utf8.ValidString(fragment) {
			t.Fatal("bad fragment")
		}
	}
	joined := strings.Join(fragments, "")
	if strings.Contains(joined, "{{") || !strings.Contains(joined, "git_branch_hint: unknown") {
		t.Fatal("unrendered input")
	}
	consolidation := ConsolidationPrompt("/real/memory", true)
	if strings.Contains(consolidation, "{{") || !strings.Contains(consolidation, "Memory extensions (under /real/memory/extensions/):") || !strings.Contains(consolidation, DiffFile) {
		t.Fatal("unrendered consolidation")
	}
	bare := ConsolidationPrompt("/real/memory", false)
	if strings.Contains(bare, "{{") || strings.Contains(bare, "/real/memory/extensions") || strings.Contains(bare, "Optional source-specific inputs") || !strings.Contains(bare, DiffFile) {
		t.Fatal("consolidation without extensions describes them")
	}
	if RolloutTokenLimit(0) != 150000 || RolloutTokenLimit(200000) != 133000 {
		t.Fatal(RolloutTokenLimit(200000))
	}
}
