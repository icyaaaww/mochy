package domain

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Full tailText (ForegroundAccessGuide + a saturated 300-token Available
// Sections list) must stay <= 800 estimated tokens across both cloud and host
// deployments so EpochMaxTokens (5,200) always reserves >= 1,200 tokens for
// pinned sections after global's 3,200-token summary.
func TestTailTextBudgetUnder800Tokens(t *testing.T) {
	var secs []SectionInfo
	for i := range 25 {
		secs = append(secs, SectionInfo{
			Name:        fmt.Sprintf("project-section-%02d", i),
			Description: "Long-lived architecture notes, operational constraints, and conventions for this area.",
		})
	}
	fullMap := sectionMap(secs, secs, true, SectionsListMaxToks, EpochMaxLines)
	if mapToks := lineTokens(fullMap); mapToks > SectionsListMaxToks {
		t.Fatalf("sectionMap exceeded SectionsListMaxToks: %d > %d", mapToks, SectionsListMaxToks)
	}
	for name, root := range map[string]string{
		"cloud": "",
		"host":  "/home/user/.agents/memories",
	} {
		guide, opens := ForegroundAccessGuide(root, true, true)
		if !opens {
			t.Fatalf("%s guide opens = false", name)
		}
		tail := joinBlocks(fullMap, strings.TrimSpace(guide))
		if toks := EstimateTokens(tail); toks > 800 {
			t.Fatalf("%s tailText = %d estimated tokens, want <= 800:\n%s", name, toks, tail)
		}
		if ltoks := lineTokens(tail); ltoks > 800 {
			t.Fatalf("%s tailText lineTokens = %d, want <= 800", name, ltoks)
		}
	}

	// Very long CJK host root + saturated sections directory must still keep
	// tailText <= 800 tokens inside AssembleEpochSummary without starving pinned sections.
	longCJKRoot := "/home/u/" + strings.Repeat("长", 60) + "/.agents/memories"
	longGuide, opens := ForegroundAccessGuide(longCJKRoot, true, true)
	if !opens {
		t.Fatal("long CJK host guide opens = false")
	}
	pinnedSec := SectionInfo{
		Name:        "core-work",
		Description: "Core work rules",
		Summary:     ActiveCardsHeading + "\n" + strings.Repeat("- [Rule](sections/core-work/cards/r.md) — Keep deployments rollback-safe.\n", 8),
	}
	allSecs := append([]SectionInfo{pinnedSec}, secs...)
	globalMax := ActiveCardsHeading + "\n" + strings.Repeat("- [Global](global/cards/g.md) — Primary editor is Neovim with Go LSP and Conventional Commits in English.\n", 30)
	assembled := AssembleEpochSummary(globalMax, allSecs, []string{"core-work"}, longGuide, true)
	if toks := EstimateTokens(assembled); toks > EpochMaxTokens {
		t.Fatalf("long CJK root assembled epoch = %d tokens > EpochMaxTokens=%d", toks, EpochMaxTokens)
	}
	if !strings.Contains(assembled, "### Section: core-work") {
		t.Fatalf("long CJK root starved pinned section:\n%s", assembled)
	}
	// Verify dynamic mapBudget caps tailText to <= 800 tokens.
	trimmedGuide := strings.TrimSpace(longGuide)
	dynBudget := min(SectionsListMaxToks, max(800-lineTokens(trimmedGuide), 0))
	dynTail := joinBlocks(sectionMap(allSecs, allSecs, true, dynBudget, EpochMaxLines), trimmedGuide)
	if ltoks := lineTokens(dynTail); ltoks > 800 {
		t.Fatalf("long CJK root dynamic tailText = %d tokens, want <= 800", ltoks)
	}
}

// formatActiveCardLine collapses whitespace/newlines on both Title and Summary,
// escapes ']' in Title to prevent broken Markdown links, soft-truncates long
// summaries to MaxRenderedCardSummaryTokens (110) on valid UTF-8 boundaries
// (including "…"), and guarantees an abnormally huge first card never breaks
// RenderSummary into an empty string.
func TestFormatActiveCardLineSanitizationAndSoftTruncation(t *testing.T) {
	c := CardEntry{
		RelPath: "global/cards/tricky.md",
		Card: Card{
			ID:      "c-tricky",
			Title:   `Line1` + "\r\n" + `Line2` + "\t" + `[Tag] C:\path\` + "\n" + `Extra`,
			Summary: "First sentence.\nSecond\t\tsentence.\r\n" + strings.Repeat("重要规则与约束详情，", 30),
		},
	}
	line := formatActiveCardLine(c)
	if strings.ContainsAny(line, "\r\n\t") {
		t.Fatalf("rendered line contains control whitespace: %q", line)
	}
	if !strings.Contains(line, `\[Tag\] C:\\path\\`) {
		t.Fatalf("rendered line did not escape '\\', '[', and ']' in title: %q", line)
	}
	if !utf8.ValidString(line) {
		t.Fatalf("rendered line is not valid UTF-8: %q", line)
	}
	_, renderedSum, ok := strings.Cut(line, " — ")
	if !ok {
		t.Fatalf("rendered line missing summary separator: %q", line)
	}
	if !strings.HasSuffix(renderedSum, "…") {
		t.Fatalf("oversized summary not soft-truncated with ellipsis: %q", renderedSum)
	}
	if toks := EstimateTokens(renderedSum); toks > MaxRenderedCardSummaryTokens {
		t.Fatalf("rendered summary = %d tokens, want <= %d", toks, MaxRenderedCardSummaryTokens)
	}

	// Abnormally huge first card (5KB title + 10KB summary) must still render a
	// valid non-empty summary without breaking the entire frontpage empty.
	giant := []CardEntry{
		{
			RelPath: "global/cards/giant.md",
			Card: Card{
				ID:      "c-giant",
				Title:   strings.Repeat("超大标题]", 200),
				Summary: strings.Repeat("超长摘要正文内容。", 500),
			},
		},
		{
			RelPath: "global/cards/normal.md",
			Card: Card{
				ID:      "c-normal",
				Title:   "Normal",
				Summary: "Short useful fact.",
			},
		},
	}
	out := RenderSummary(giant, SummaryMaxTokens, SummaryMaxLines)
	if out == "" || !strings.Contains(out, "global/cards/giant.md") || !strings.Contains(out, "global/cards/normal.md") {
		t.Fatalf("RenderSummary dropped giant/normal cards:\n%s", out)
	}
}

// SelectActiveCards enforces maxPinnedSlots = 8: at most 8 pinned cards occupy
// the guaranteed pinned zone, and overflow pinned cards compete fairly by score
// against non-pinned cards in the remaining 16 slots so pinning 24+ cards
// cannot starve active non-pinned rotation.
func TestSelectActiveCardsMaxPinnedSlotsGuardrail(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var cards []CardEntry
	stats := map[string]CardStats{}
	// 12 pinned cards: first 8 have high heat, last 4 are cold (old).
	for i := range 12 {
		rel := fmt.Sprintf("global/cards/pin-%02d.md", i)
		upd := now.Add(-time.Duration(i+1) * time.Hour)
		reads := int64(20 - i)
		if i >= 8 {
			upd = now.Add(-120 * 24 * time.Hour)
			reads = 0
		}
		cards = append(cards, CardEntry{
			RelPath: rel,
			Card:    Card{ID: fmt.Sprintf("c-pin-%02d", i), Title: rel, Summary: "pinned", Pinned: true, UpdatedAt: upd},
		})
		stats[rel] = CardStats{ReadCount: reads, CreatedAt: upd}
	}
	// 20 active hot non-pinned cards.
	for i := range 20 {
		rel := fmt.Sprintf("global/cards/hot-%02d.md", i)
		upd := now.Add(-time.Duration(i+1) * time.Minute)
		cards = append(cards, CardEntry{
			RelPath: rel,
			Card:    Card{ID: fmt.Sprintf("c-hot-%02d", i), Title: rel, Summary: "hot", Pinned: false, UpdatedAt: upd},
		})
		stats[rel] = CardStats{ReadCount: 15, CreatedAt: upd}
	}

	got := SelectActiveCards(cards, stats, now, 24)
	if len(got) != 24 {
		t.Fatalf("len(got) = %d, want 24", len(got))
	}
	pinnedCount := 0
	for i, c := range got {
		if i < 8 && !c.Card.Pinned {
			t.Fatalf("slot %d = %s (pinned=false), want top 8 pinned first", i, c.RelPath)
		}
		if c.Card.Pinned {
			pinnedCount++
		}
	}
	if pinnedCount != 8 {
		t.Fatalf("selected %d pinned cards, want exactly 8 (cold overflow pins must lose to hot non-pinned cards)", pinnedCount)
	}
}

// End-to-end full-line budget verification under SummaryMaxTokens = 3200 and
// EpochMaxTokens = 5200: 24 realistic 2-3 sentence hybrid summaries render into
// global/summary.md (~22-24 cards) and leave >= 1,200 tokens for pinned sections.
func TestFullLineBudgetForHybridSummariesAndPinnedSections(t *testing.T) {
	var cards []CardEntry
	for i := range 24 {
		sum := "Primary editor is Neovim with Go LSP and Vim keybindings everywhere. Commits use Conventional Commits in English. Open for plugin setup details."
		if i%2 == 1 {
			sum = "后端强制使用 GOWORK=off 与 Conventional Commits 英文提交，绝不直接推 main 分支。本地开发使用 SQLite，多实例云端使用 PostgreSQL。打开查看详细门禁命令。"
		}
		cards = append(cards, CardEntry{
			RelPath: fmt.Sprintf("global/cards/topic-card-%02d.md", i),
			Card: Card{
				ID:      fmt.Sprintf("c-topic-%02d", i),
				Title:   fmt.Sprintf("Workflow Rule %02d", i),
				Summary: sum,
			},
		})
	}
	rendered := RenderSummary(cards, SummaryMaxTokens, SummaryMaxLines)
	renderedCards := strings.Count(rendered, "\n- [")
	if renderedCards < 22 {
		t.Fatalf("rendered only %d/24 hybrid-summary cards under SummaryMaxTokens=%d (tokens=%d)", renderedCards, SummaryMaxTokens, EstimateTokens(rendered))
	}
	if toks := EstimateTokens(rendered); toks > SummaryMaxTokens {
		t.Fatalf("rendered summary = %d tokens > SummaryMaxTokens=%d", toks, SummaryMaxTokens)
	}

	pinnedBody := ActiveCardsHeading + "\n" + strings.Repeat("- [Pinned Card](sections/work/cards/p.md) — Key production deployment rule for this service.\n", 15)
	secs := []SectionInfo{
		{Name: "work", Description: "Work rules", Summary: pinnedBody},
		{Name: "personal", Description: "Personal notes", Summary: ActiveCardsHeading + "\n- [P](sections/personal/cards/a.md) — Note.\n"},
	}
	guide, _ := ForegroundAccessGuide("", true, true)
	assembled := AssembleEpochSummary(rendered, secs, []string{"work"}, guide, true)
	if toks := EstimateTokens(assembled); toks > EpochMaxTokens {
		t.Fatalf("assembled epoch = %d tokens > EpochMaxTokens=%d", toks, EpochMaxTokens)
	}
	if !strings.Contains(assembled, "### Section: work") || !strings.Contains(assembled, "Pinned Card") {
		t.Fatalf("assembled epoch starved pinned section:\n%s", assembled)
	}
}
