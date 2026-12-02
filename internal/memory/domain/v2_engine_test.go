package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestCardRoundTripAndValidation(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	c := Card{
		ID:      "c-go-style",
		Title:   "Go Style Preferences",
		Summary: "Prefers table-driven tests and explicit error handling.",
		Dimensions: CardDimensions{
			Topic:  []string{"go", "testing"},
			Kind:   "preference",
			Period: "2026-11",
		},
		Sources: []CardSource{
			{TreeID: "t1", BranchID: "b1", FromSeq: 2, ToSeq: 8, At: now.Format(time.RFC3339)},
			{TreeID: "t2", BranchID: "b2", FromSeq: 3, ToSeq: 5, NodeID: "n9", Idx: 0, HasAttach: true},
		},
		Links:      []string{"sections/work-mochy/cards/arch.md"},
		Supersedes: []string{"c-old-style"},
		Origin:     OriginExplicit,
		Pinned:     true,
		UpdatedAt:  now,
		Body:       "Always run tests with -race.",
	}
	raw, err := FormatCard(c)
	if err != nil {
		t.Fatalf("FormatCard: %v", err)
	}
	if strings.Contains(string(raw), "<!--") {
		t.Fatalf("card contains HTML comment: %s", raw)
	}
	got, err := ParseCard(raw)
	if err != nil {
		t.Fatalf("ParseCard: %v", err)
	}
	if got.ID != c.ID || got.Title != c.Title || got.Summary != c.Summary || !got.Pinned || got.Origin != OriginExplicit {
		t.Fatalf("parsed card mismatch: %+v", got)
	}
	if len(got.Sources) != 2 || got.Sources[0].BranchID != "b1" || got.Sources[1].NodeID != "n9" {
		t.Fatalf("parsed sources mismatch: %+v", got.Sources)
	}
	if len(got.Links) != 1 || got.Links[0] != "sections/work-mochy/cards/arch.md" {
		t.Fatalf("parsed links mismatch: %+v", got.Links)
	}
	if len(got.Supersedes) != 1 || got.Supersedes[0] != "c-old-style" {
		t.Fatalf("parsed supersedes mismatch: %+v", got.Supersedes)
	}

	// Reject oversized card (> 16 KiB).
	big := c
	big.Body = strings.Repeat("a", MaxCardBytes+10)
	if _, err := FormatCard(big); err == nil {
		t.Fatal("expected error for >16KiB card")
	}
	// Reject pseudo-URI in links or sources.
	badLink := c
	badLink.Links = []string{"memory:/_global/cards/foo.md"}
	if _, err := FormatCard(badLink); err == nil {
		t.Fatal("expected error for pseudo-URI link")
	}
	badSrc := c
	badSrc.Sources = []CardSource{{TreeID: "space:/t1", BranchID: "b1", FromSeq: 1, ToSeq: 2}}
	if _, err := FormatCard(badSrc); err == nil {
		t.Fatal("expected error for pseudo-URI source")
	}

	// Taint source retraction helpers.
	if HasOnlySourceBranch(got, "b1") {
		t.Fatal("card backed by b1 and b2 must not be HasOnlySourceBranch(b1)")
	}
	stripped, changed := RemoveSourceBranch(got, "b1")
	if !changed || len(stripped.Sources) != 1 || stripped.Sources[0].BranchID != "b2" {
		t.Fatalf("RemoveSourceBranch(b1) = (%+v, %v)", stripped.Sources, changed)
	}
	if !HasOnlySourceBranch(stripped, kernel.BranchID("b2")) {
		t.Fatal("card now solely backed by b2 must be HasOnlySourceBranch(b2)")
	}
}

func TestSummarySelectionMarkerlessDiffAndBudgets(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-12 * time.Hour)

	cards := []CardEntry{
		{RelPath: "_global/cards/hidden.md", Card: Card{ID: "c-0", Title: "Hidden", Summary: "hidden", UpdatedAt: recent, FrontpageHidden: true}},
		{RelPath: "_global/cards/pinned.md", Card: Card{ID: "c-1", Title: "Pinned", Summary: "pinned card", UpdatedAt: old, Pinned: true}},
		{RelPath: "_global/cards/hot.md", Card: Card{ID: "c-2", Title: "Hot", Summary: "frequently read", UpdatedAt: old}},
		{RelPath: "_global/cards/brand-new.md", Card: Card{ID: "c-3", Title: "Brand New", Summary: "created today", UpdatedAt: recent}},
		{RelPath: "_global/cards/cold.md", Card: Card{ID: "c-4", Title: "Cold", Summary: "old and unused", UpdatedAt: old}},
	}
	stats := map[string]CardStats{
		"_global/cards/hot.md":       {ReadCount: 20, CitedCount: 5, LastUsedAt: &now, CreatedAt: old},
		"_global/cards/brand-new.md": {ReadCount: 0, CreatedAt: recent},
		"_global/cards/cold.md":      {ReadCount: 1, LastUsedAt: &old, CreatedAt: old},
	}

	selected := SelectActiveCards(cards, stats, now, 3)
	if len(selected) != 3 {
		t.Fatalf("selected len = %d, want 3", len(selected))
	}
	if selected[0].RelPath != "_global/cards/pinned.md" {
		t.Fatalf("slot 0 = %s, want pinned", selected[0].RelPath)
	}
	seenPaths := map[string]bool{}
	for _, s := range selected {
		seenPaths[s.RelPath] = true
		if s.RelPath == "_global/cards/hidden.md" {
			t.Fatal("frontpage_hidden card leaked into Active Cards")
		}
	}
	if !seenPaths["_global/cards/hot.md"] || !seenPaths["_global/cards/brand-new.md"] {
		t.Fatalf("expected hot and recent brand-new card in selection, got %v", seenPaths)
	}

	baseline := RenderSummary("## Preferences\n- Uses Go 1.24.\n- Prefers tabs.", selected, SummaryMaxTokens, SummaryMaxLines)
	if strings.Contains(baseline, "<!--") {
		t.Fatalf("summary must be markerless (zero HTML comments): %s", baseline)
	}

	// Manual edit 1: delete one link from ## Active Cards without editing inline facts.
	lines := strings.Split(baseline, "\n")
	var removedHot []string
	for _, l := range lines {
		if strings.Contains(l, "_global/cards/hot.md") {
			continue
		}
		removedHot = append(removedHot, l)
	}
	diff1 := ClassifySummaryEdit(baseline, strings.Join(removedHot, "\n"))
	if diff1.InlineChanged {
		t.Fatalf("link removal should not mark InlineChanged: %+v", diff1)
	}
	if len(diff1.RemovedActivePaths) != 1 || diff1.RemovedActivePaths[0] != "_global/cards/hot.md" {
		t.Fatalf("RemovedActivePaths = %v, want [_global/cards/hot.md]", diff1.RemovedActivePaths)
	}

	// Manual edit 2: edit inline fact.
	editedInline := strings.Replace(baseline, "Prefers tabs.", "Prefers spaces.", 1)
	diff2 := ClassifySummaryEdit(baseline, editedInline)
	if !diff2.InlineChanged || !strings.Contains(diff2.InlineDiff, "- - Prefers tabs.") || !strings.Contains(diff2.InlineDiff, "+ - Prefers spaces.") {
		t.Fatalf("inline edit diff = %+v", diff2)
	}

	// Epoch assembly enforces <= 4000 tokens and <= 200 lines.
	hugeGlobal := strings.Repeat("- core fact line\n", 150)
	assembled := AssembleEpochSummary(hugeGlobal, nil, []SectionInfo{{Name: "work", Description: "Mochy backend"}}, ForegroundAccessGuide("", true, true))
	if EstimateTokens(assembled) > EpochMaxTokens || countLines(assembled) > EpochMaxLines {
		t.Fatalf("epoch assembly exceeded budget: tokens=%d lines=%d", EstimateTokens(assembled), countLines(assembled))
	}
	if !strings.Contains(assembled, AvailableSectionsHeading) || !strings.Contains(assembled, "sections/work/summary.md") {
		t.Fatalf("missing Available Sections in epoch: %s", assembled)
	}
}

func TestSchedulingCoarseningAndPreRecallHelpers(t *testing.T) {
	if got := ComputeDueDelay(15_000); got != 0 {
		t.Fatalf("ComputeDueDelay(15K) = %v, want 0", got)
	}
	if got := ComputeDueDelay(500); got != ShortChatIdleDelay {
		t.Fatalf("ComputeDueDelay(500) = %v, want %v", got, ShortChatIdleDelay)
	}
	if got := ComputeDueDelay(5_000); got != MediumChatIdleDelay {
		t.Fatalf("ComputeDueDelay(5K) = %v, want %v", got, MediumChatIdleDelay)
	}
	if got := CoarsenedSliceBudget(200_000, 1, time.Hour); got != NormalSliceTokens {
		t.Fatalf("normal slice = %d, want %d", got, NormalSliceTokens)
	}
	if got := CoarsenedSliceBudget(80_000, 10, time.Hour); got != 40_000 {
		t.Fatalf("coarsened 80K window = %d, want 40000", got)
	}
	if got := CoarsenedSliceBudget(16_000, 1, time.Hour); got != 8_000 {
		t.Fatalf("small window budget = %d, want half the window", got)
	}
	if got := CoarsenedSliceBudget(200_000, 1, 5*24*time.Hour); got != MaxCoarsenSliceTokens {
		t.Fatalf("coarsened 200K window = %d, want %d", got, MaxCoarsenSliceTokens)
	}
	if PickBatchOrder(1) || PickBatchOrder(2) || PickBatchOrder(3) || !PickBatchOrder(4) {
		t.Fatal("PickBatchOrder anti-starvation cadence mismatch")
	}

	block := FormatPreRecall([]CardEntry{
		{RelPath: "_global/cards/go.md", Card: Card{Summary: "Uses Go"}},
	}, PreRecallMaxTokens)
	paths := ParseRecalledPaths(block)
	if len(paths) != 1 || paths[0] != "_global/cards/go.md" {
		t.Fatalf("ParseRecalledPaths = %v", paths)
	}
	v1 := EmbedText("golang testing preferences")
	v2 := EmbedText("golang testing preferences")
	if CosineSimilarity(v1, v2) < 0.99 {
		t.Fatalf("identical text cosine = %f", CosineSimilarity(v1, v2))
	}
}

// An owner who deletes only the Active Cards heading removes no card: the
// trailing card links are still the list. Deleting the links too removes them.
func TestSummaryWithoutHeadingKeepsTrailingLinks(t *testing.T) {
	cards := []CardEntry{
		{RelPath: GlobalCardsPrefix + "a.md", Card: Card{ID: "c-a", Title: "A", Summary: "a"}},
		{RelPath: GlobalCardsPrefix + "b.md", Card: Card{ID: "c-b", Title: "B", Summary: "b"}},
	}
	base := RenderSummary("- Fact one", cards, SummaryMaxTokens, SummaryMaxLines)
	noHeading := strings.Replace(base, ActiveCardsHeading+"\n", "", 1)
	if d := ClassifySummaryEdit(base, noHeading); len(d.RemovedActivePaths) != 0 || d.InlineChanged {
		t.Fatalf("deleting only the heading = %+v, want no change", d)
	}
	inline, paths := SplitSummary(noHeading)
	if inline != "- Fact one" || len(paths) != 2 {
		t.Fatalf("SplitSummary without heading = %q %v", inline, paths)
	}
	if d := ClassifySummaryEdit(base, "- Fact one\n"); len(d.RemovedActivePaths) != 2 || d.InlineChanged {
		t.Fatalf("deleting heading and links = %+v, want both links removed", d)
	}
}

// An oversized global summary is cut to fit; the sections list and the access
// guide keep their place at the end of the Epoch block.
func TestEpochKeepsSectionsAndGuideOverAHugeSummary(t *testing.T) {
	huge := strings.Repeat("- core fact line that is long enough to cost tokens\n", 400)
	guide := ForegroundAccessGuide("", true, true)
	got := AssembleEpochSummary(huge, nil, []SectionInfo{{Name: "work", Description: "backend"}}, guide)
	if EstimateTokens(got) > EpochMaxTokens || countLines(got) > EpochMaxLines {
		t.Fatalf("epoch over budget: tokens=%d lines=%d", EstimateTokens(got), countLines(got))
	}
	if !strings.Contains(got, "sections/work/summary.md") || !strings.HasSuffix(got, guide) {
		t.Fatalf("sections list or guide cut from the epoch block:\n%s", got[max(0, len(got)-600):])
	}
	if !strings.HasPrefix(got, "- core fact line") {
		t.Fatalf("epoch block does not start with the summary's leading facts")
	}
}

// Sources written as a flow list of maps are read like the block form, so a
// card's provenance, and its retraction, do not depend on the YAML style.
func TestCardFlowStyleSources(t *testing.T) {
	raw := "---\nid: c-x\ntitle: X\nsummary: x\nsources: [{tree_id: t1, branch_id: b1, from_seq: 2, to_seq: 5}, {branch_id: b2}]\n---\nbody\n"
	c, err := ParseCard([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Sources) != 2 || c.Sources[0].BranchID != "b1" || c.Sources[0].ToSeq != 5 || c.Sources[1].BranchID != "b2" {
		t.Fatalf("sources = %+v", c.Sources)
	}
	if HasOnlySourceBranch(c, "b1") {
		t.Fatal("a card with two source branches counted as backed by one")
	}
}

// The deployment's default memory model is the previous release's
// consolidation model, else its extract model.
func TestDefaultMemoryModel(t *testing.T) {
	for _, c := range []struct{ extract, consolidate, want string }{
		{"", "", ""}, {"x", "", "x"}, {"x", "c", "c"}, {"", "c", "c"},
	} {
		if got := (Config{ExtractModel: c.extract, ConsolidationModel: c.consolidate}).DefaultMemoryModel(); got != c.want {
			t.Fatalf("DefaultMemoryModel(%q, %q) = %q, want %q", c.extract, c.consolidate, got, c.want)
		}
	}
}
