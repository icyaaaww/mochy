package domain

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Token-first budget ceilings (with line caps as readability guardrails).
const (
	EpochMaxTokens      = 4000
	EpochMaxLines       = 200
	SummaryMaxTokens    = 2000
	SummaryMaxLines     = 100
	SectionsListMaxToks = 300
	PreRecallMaxTokens  = 400
	PreRecallMaxHits    = 5
	EpisodeMaxTokens    = 800

	ActiveCardsHeading       = "## Active Cards"
	AvailableSectionsHeading = "## Available Sections"
	PreRecallOpenTag         = "<memory_recall>"
	PreRecallCloseTag        = "</memory_recall>"

	recentCardWindow = 7 * 24 * time.Hour
	recentCardSlots  = 2
	decayHalfLifeDay = 14.0
)

// CardEntry pairs a parsed Card with its memory-root relative path.
type CardEntry struct {
	RelPath string
	Card    Card
}

// SectionInfo describes one available section for the dynamic Available
// Sections directory: Description is the first line of Summary, the
// section's summary.md, "" when it has none.
type SectionInfo struct {
	Name        string
	Description string
	Summary     string
}

// SummaryEditDiff classifies a markerless manual edit between the last
// generated summary baseline and the current summary file content.
type SummaryEditDiff struct {
	RemovedActivePaths []string
	ReorderedActive    bool
	InlineChanged      bool
	InlineDiff         string
}

func estimatedTokens(asciiBytes, nonASCII int) int {
	return (asciiBytes+3)/4 + (nonASCII*3+1)/2
}

// EstimateTokens returns a deterministic conservative token estimate for text.
// ASCII characters count at ~1 token per 4 chars; CJK/non-ASCII runes count ~1.5 tokens.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	var asciiBytes, nonASCII int
	for _, r := range text {
		if r < unicode.MaxASCII {
			asciiBytes++
		} else {
			nonASCII++
		}
	}
	return estimatedTokens(asciiBytes, nonASCII)
}

// Superseded is the set of card IDs that another card's supersedes names: a
// corrected fact, never offered again beside its correction.
func Superseded(cards []CardEntry) map[string]bool {
	out := map[string]bool{}
	for _, c := range cards {
		for _, id := range c.Card.Supersedes {
			if id != c.Card.ID {
				out[id] = true
			}
		}
	}
	return out
}

// SelectActiveCards deterministically chooses up to maxCards visible cards for
// the ## Active Cards section:
//   - Skips any card marked FrontpageHidden in frontmatter or stats, and any
//     card another card supersedes.
//   - Pinned cards come first (sorted by heat*decay DESC, id ASC).
//   - Reserves up to recentCardSlots slots for recently created/updated cards
//     (within 7 days) so brand-new cards are not starved.
//   - Ranks remaining cards by heat * time_decay, breaking ties by Card.ID then RelPath.
func SelectActiveCards(cards []CardEntry, stats map[string]CardStats, now time.Time, maxCards int) []CardEntry {
	if maxCards <= 0 || len(cards) == 0 {
		return nil
	}
	type scored struct {
		entry  CardEntry
		score  float64
		recent bool
		pinned bool
	}
	var pinnedList, rest []scored
	superseded := Superseded(cards)
	for _, c := range cards {
		st := stats[c.RelPath]
		if c.Card.FrontpageHidden || st.FrontpageHidden || superseded[c.Card.ID] {
			continue
		}
		heat := float64(st.ReadCount) + 2.0*float64(st.CitedCount) + 1.0
		refTime := c.Card.UpdatedAt
		if st.LastUsedAt != nil && st.LastUsedAt.After(refTime) {
			refTime = *st.LastUsedAt
		}
		if refTime.IsZero() && !st.CreatedAt.IsZero() {
			refTime = st.CreatedAt
		}
		ageDays := 0.0
		if !refTime.IsZero() && now.After(refTime) {
			ageDays = now.Sub(refTime).Hours() / 24.0
		}
		decay := 1.0 / (1.0 + ageDays/decayHalfLifeDay)
		sc := heat * decay
		if math.IsNaN(sc) || math.IsInf(sc, 0) {
			sc = 0
		}
		created := c.Card.UpdatedAt
		if !st.CreatedAt.IsZero() {
			created = st.CreatedAt
		}
		isRecent := !created.IsZero() && now.Sub(created) <= recentCardWindow && now.Sub(created) >= -24*time.Hour
		item := scored{entry: c, score: sc, recent: isRecent, pinned: c.Card.Pinned}
		if c.Card.Pinned {
			pinnedList = append(pinnedList, item)
		} else {
			rest = append(rest, item)
		}
	}
	cmpScored := func(a, b scored) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.entry.Card.ID, b.entry.Card.ID), strings.Compare(a.entry.RelPath, b.entry.RelPath))
	}
	slices.SortFunc(pinnedList, cmpScored)
	slices.SortFunc(rest, cmpScored)

	out := make([]CardEntry, 0, min(maxCards, len(pinnedList)+len(rest)))
	used := map[string]bool{}
	for _, p := range pinnedList {
		if len(out) >= maxCards {
			return out
		}
		out = append(out, p.entry)
		used[p.entry.RelPath] = true
	}

	// Reserve guaranteed slots for recent new cards before filling remaining slots by heat.
	remSlots := maxCards - len(out)
	if remSlots <= 0 {
		return out
	}
	var recentCandidates []scored
	for _, r := range rest {
		if r.recent {
			recentCandidates = append(recentCandidates, r)
		}
	}
	slices.SortFunc(recentCandidates, func(a, b scored) int {
		if !a.entry.Card.UpdatedAt.Equal(b.entry.Card.UpdatedAt) {
			if a.entry.Card.UpdatedAt.After(b.entry.Card.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmpScored(a, b)
	})
	wantRecent := min(recentCardSlots, len(recentCandidates), remSlots)
	hotSlots := remSlots - wantRecent

	for _, r := range rest {
		if hotSlots <= 0 {
			break
		}
		if used[r.entry.RelPath] {
			continue
		}
		out = append(out, r.entry)
		used[r.entry.RelPath] = true
		hotSlots--
	}
	for _, r := range recentCandidates {
		if len(out) >= maxCards {
			break
		}
		if used[r.entry.RelPath] {
			continue
		}
		out = append(out, r.entry)
		used[r.entry.RelPath] = true
	}
	for _, r := range rest {
		if len(out) >= maxCards {
			break
		}
		if used[r.entry.RelPath] {
			continue
		}
		out = append(out, r.entry)
		used[r.entry.RelPath] = true
	}
	return out
}

// SplitSummary splits a markerless summary.md into its upper inline body and
// the ordered list of card relative paths referenced under ## Active Cards.
func SplitSummary(content string) (string, []string) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	idx := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == ActiveCardsHeading {
			idx = i
			break
		}
	}
	if idx < 0 {
		// Without the heading, the trailing run of card links is still the
		// list: an owner who deleted only the heading removed no card.
		end := len(lines)
		var paths []string
		for i := len(lines) - 1; i >= 0; i-- {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "" {
				continue
			}
			p, ok := parseActiveCardLink(trimmed)
			if !ok {
				break
			}
			paths, end = append([]string{p}, paths...), i
		}
		return strings.TrimSpace(strings.Join(lines[:end], "\n")), paths
	}
	inline := strings.TrimSpace(strings.Join(lines[:idx], "\n"))
	var paths []string
	for _, line := range lines[idx+1:] {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			break
		}
		if p, ok := parseActiveCardLink(trimmed); ok {
			paths = append(paths, p)
		}
	}
	return inline, paths
}

// parseActiveCardLink extracts the target relPath from "- [Title](rel/path.md) — Summary".
func parseActiveCardLink(line string) (string, bool) {
	if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
		return "", false
	}
	openBracket := strings.Index(line, "](")
	if openBracket < 0 {
		return "", false
	}
	rest := line[openBracket+2:]
	closeParen := strings.IndexByte(rest, ')')
	if closeParen <= 0 {
		return "", false
	}
	target := strings.TrimSpace(rest[:closeParen])
	if err := ValidateRelPath(target); err != nil {
		return "", false
	}
	return target, true
}

// RenderSummary renders a clean markerless summary.md (zero HTML comments)
// under maxTokens and maxLines, preserving core inline facts before trimming
// lower-priority Active Cards entries.
func RenderSummary(inlineBody string, activeCards []CardEntry, maxTokens, maxLines int) string {
	if maxTokens <= 0 {
		maxTokens = SummaryMaxTokens
	}
	if maxLines <= 0 {
		maxLines = SummaryMaxLines
	}
	inline := strings.TrimSpace(strings.ReplaceAll(inlineBody, "\r\n", "\n"))
	inline = trimToBudget(inline, maxTokens, maxLines)
	if len(activeCards) == 0 {
		if inline == "" {
			return ""
		}
		return inline + "\n"
	}

	var b strings.Builder
	if inline != "" {
		b.WriteString(inline)
		b.WriteString("\n\n")
	}
	b.WriteString(ActiveCardsHeading)
	b.WriteByte('\n')

	baseTokens := EstimateTokens(b.String())
	baseLines := countLines(b.String())
	added := 0
	for _, c := range activeCards {
		line := formatActiveCardLine(c)
		lt := EstimateTokens(line)
		if baseTokens+lt > maxTokens || baseLines+1 > maxLines {
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
		baseTokens += lt
		baseLines++
		added++
	}
	if added == 0 {
		if inline == "" {
			return ""
		}
		return inline + "\n"
	}
	return b.String()
}

func formatActiveCardLine(c CardEntry) string {
	title := strings.TrimSpace(c.Card.Title)
	if title == "" {
		title = c.RelPath
	}
	sum := strings.TrimSpace(c.Card.Summary)
	if sum == "" {
		return fmt.Sprintf("- [%s](%s)", title, c.RelPath)
	}
	return fmt.Sprintf("- [%s](%s) — %s", title, c.RelPath, sum)
}

// ClassifySummaryEdit compares a previously generated summary baseline against
// current file content without relying on HTML comment markers.
func ClassifySummaryEdit(baseline, current string) SummaryEditDiff {
	baseInline, baseActive := SplitSummary(baseline)
	curInline, curActive := SplitSummary(current)

	curSet := make(map[string]bool, len(curActive))
	for _, p := range curActive {
		curSet[p] = true
	}
	var removed []string
	var keptBase []string
	for _, p := range baseActive {
		if !curSet[p] {
			removed = append(removed, p)
		} else {
			keptBase = append(keptBase, p)
		}
	}
	var keptCur []string
	baseSet := make(map[string]bool, len(baseActive))
	for _, p := range baseActive {
		baseSet[p] = true
	}
	for _, p := range curActive {
		if baseSet[p] {
			keptCur = append(keptCur, p)
		}
	}
	reordered := !slices.Equal(keptBase, keptCur)

	inlineChanged := normalizeInline(baseInline) != normalizeInline(curInline)
	inlineDiff := ""
	if inlineChanged {
		inlineDiff = buildLineDiff(baseInline, curInline)
	}
	return SummaryEditDiff{
		RemovedActivePaths: removed,
		ReorderedActive:    reordered,
		InlineChanged:      inlineChanged,
		InlineDiff:         inlineDiff,
	}
}

func normalizeInline(s string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.Join(lines, "\n")
}

func buildLineDiff(before, after string) string {
	bLines := nonEmptyLines(before)
	aLines := nonEmptyLines(after)
	aSet := make(map[string]int, len(aLines))
	for _, l := range aLines {
		aSet[l]++
	}
	bSet := make(map[string]int, len(bLines))
	for _, l := range bLines {
		bSet[l]++
	}
	var out []string
	for _, l := range bLines {
		if aSet[l] > 0 {
			aSet[l]--
		} else {
			out = append(out, "- "+l)
		}
	}
	for _, l := range aLines {
		if bSet[l] > 0 {
			bSet[l]--
		} else {
			out = append(out, "+ "+l)
		}
	}
	return strings.Join(out, "\n")
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// AssembleEpochSummary deterministically combines the global summary, the
// summaries of the sections named in pinned, the dynamically built
// Available Sections (<= 300 tokens) and the access guide under the global
// Epoch cap (<= 4,000 tokens and <= 200 lines). A pinned section whose
// summary made it in is not listed among the available ones; one without a
// summary, or left with no room for a line of it, stays listed.
//
// withMap is whether the run can open the files the list names: without it,
// no list is shown; with it and no section at all, the list says so.
func AssembleEpochSummary(globalSummary string, sections []SectionInfo, pinned []string, rootGuide string, withMap bool) string {
	// The sections list and the guide are small and bounded; they keep their
	// place, measured with every section listed, and the summaries share
	// what is left, each keeping its leading lines: inline facts first, card
	// routing last. The global summary goes first, the pinned ones then share
	// the rest. Spending is counted as the final cap counts it, line by line,
	// blank separators included, and the list rendered at the end stays
	// within the room measured for it, so the cap never reaches the tail.
	full := sectionMap(sections, sections, withMap, SectionsListMaxToks, EpochMaxLines)
	tailText := joinBlocks(full, strings.TrimSpace(rootGuide))
	tokens, lines := EpochMaxTokens-lineTokens(tailText), EpochMaxLines-countLines(tailText)
	if tailText != "" {
		lines--
	}
	var blocks []string
	if g := strings.TrimSpace(globalSummary); g != "" {
		text := trimToBudget(g, min(SummaryMaxTokens, tokens), min(SummaryMaxLines, lines))
		if text != "" && tokens > 0 && lines > 0 {
			blocks = append(blocks, text)
			tokens, lines = tokens-lineTokens(text), lines-countLines(text)-1
		}
	}
	texts := assembleLinked(sections, pinned, tokens, lines)
	var listed []SectionInfo
	for _, sec := range sections {
		if _, in := texts[sec.Name]; !in {
			listed = append(listed, sec)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(texts)) {
		blocks = append(blocks, texts[name])
	}
	list := sectionMap(sections, listed, withMap, lineTokens(full), countLines(full))
	if tail := joinBlocks(list, strings.TrimSpace(rootGuide)); tail != "" {
		blocks = append(blocks, tail)
	}
	if len(blocks) == 0 {
		return ""
	}
	return trimToBudget(strings.Join(blocks, "\n\n"), EpochMaxTokens, EpochMaxLines)
}

// joinBlocks is the non-empty blocks, a blank line between each.
func joinBlocks(blocks ...string) string {
	var out []string
	for _, b := range blocks {
		if b != "" {
			out = append(out, b)
		}
	}
	return strings.Join(out, "\n\n")
}

// assembleLinked is the block of each pinned section with a summary, keyed
// by name, within tokens and lines. The smallest summary, by its share of a
// summary's cap, takes its budget first; each takes at most a summary's cap
// and an even split of what the ones before it left, so a short summary
// loads whole and what it leaves goes to the longer ones. A section left
// with its heading alone loads nothing.
func assembleLinked(sections []SectionInfo, pinned []string, tokens, lines int) map[string]string {
	type candidate struct {
		name, body string
		weight     float64
	}
	var cands []candidate
	for _, sec := range sections {
		body := strings.TrimSpace(sec.Summary)
		if body == "" || !slices.Contains(pinned, sec.Name) {
			continue
		}
		w := max(float64(EstimateTokens(body))/SummaryMaxTokens, float64(countLines(body))/SummaryMaxLines)
		cands = append(cands, candidate{name: sec.Name, body: body, weight: w})
	}
	slices.SortStableFunc(cands, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.weight, b.weight), strings.Compare(a.name, b.name))
	})
	texts := map[string]string{}
	for i, c := range cands {
		left := len(cands) - i
		if tokens <= 0 || lines <= 0 {
			break
		}
		text := trimToBudget("### Section: "+c.name+"\n"+c.body, min(SummaryMaxTokens, tokens/left), min(SummaryMaxLines, lines/left))
		if countLines(text) < 2 {
			continue
		}
		texts[c.name] = text
		tokens, lines = tokens-lineTokens(text), lines-countLines(text)-1
	}
	return texts
}

// NoSectionsLine is the list of a memory with no section yet.
const NoSectionsLine = "No sections yet; background maintenance creates them as topics emerge."

// sectionMap is the Available Sections list shown to a run that can open
// the files: the listed sections of all, or, for a memory with no section,
// a line saying so.
func sectionMap(all, listed []SectionInfo, withMap bool, maxTokens, maxLines int) string {
	switch {
	case !withMap:
		return ""
	case len(all) == 0:
		return AvailableSectionsHeading + "\n" + NoSectionsLine
	}
	return renderAvailableSections(listed, maxTokens, maxLines)
}

// renderAvailableSections lists sections by name, as many as fit in
// maxTokens, counted line by line, and maxLines, heading included.
func renderAvailableSections(sections []SectionInfo, maxTokens, maxLines int) string {
	if len(sections) == 0 {
		return ""
	}
	sorted := slices.Clone(sections)
	slices.SortFunc(sorted, func(a, b SectionInfo) int { return strings.Compare(a.Name, b.Name) })
	out := []string{AvailableSectionsHeading}
	toks := EstimateTokens(AvailableSectionsHeading)
	for _, s := range sorted {
		if s.Name == "" {
			continue
		}
		line := fmt.Sprintf("- `sections/%s/summary.md`", s.Name)
		if desc := strings.TrimSpace(s.Description); desc != "" {
			line += " — " + desc
		}
		lt := EstimateTokens(line)
		if toks+lt > maxTokens || len(out)+1 > maxLines {
			break
		}
		out = append(out, line)
		toks += lt
	}
	if len(out) == 1 {
		return ""
	}
	return strings.Join(out, "\n")
}

// FormatPreRecall formats up to PreRecallMaxHits vector pre-recall hits as a
// compact <memory_recall> block bounded to maxTokens (default 400).
func FormatPreRecall(hits []CardEntry, maxTokens int) string {
	if len(hits) == 0 {
		return ""
	}
	if maxTokens <= 0 {
		maxTokens = PreRecallMaxTokens
	}
	var b strings.Builder
	b.WriteString(PreRecallOpenTag)
	b.WriteByte('\n')
	toks := EstimateTokens(PreRecallOpenTag + "\n" + PreRecallCloseTag)
	added := 0
	for _, h := range hits {
		if added >= PreRecallMaxHits {
			break
		}
		sum := strings.TrimSpace(h.Card.Summary)
		if sum == "" {
			sum = strings.TrimSpace(h.Card.Title)
		}
		line := fmt.Sprintf("- %s: %s", h.RelPath, sum)
		lt := EstimateTokens(line)
		if toks+lt > maxTokens {
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
		toks += lt
		added++
	}
	if added == 0 {
		return ""
	}
	b.WriteString(PreRecallCloseTag)
	return b.String()
}

// ParseRecalledPaths extracts every card relPath previously emitted inside a
// <memory_recall> injection block for Epoch-scoped deduplication.
func ParseRecalledPaths(text string) []string {
	start := strings.Index(text, PreRecallOpenTag)
	if start < 0 {
		return nil
	}
	rest := text[start+len(PreRecallOpenTag):]
	if end := strings.Index(rest, PreRecallCloseTag); end >= 0 {
		rest = rest[:end]
	}
	var out []string
	for line := range strings.SplitSeq(rest, "\n") {
		trimmed := strings.TrimSpace(line)
		item, ok := strings.CutPrefix(trimmed, "- ")
		if !ok {
			continue
		}
		p, _, ok := strings.Cut(item, ":")
		if !ok {
			continue
		}
		p = strings.TrimSpace(p)
		if ValidateRelPath(p) == nil {
			out = append(out, p)
		}
	}
	return out
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
}

// lineTokens is what trimToBudget counts for s: each line estimated on its
// own, so never less than EstimateTokens(s).
func lineTokens(s string) int {
	n := 0
	for line := range strings.SplitSeq(s, "\n") {
		n += EstimateTokens(line)
	}
	return n
}

func trimToBudget(s string, maxTokens, maxLines int) string {
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	var out []string
	toks := 0
	for _, line := range lines {
		if len(out) >= maxLines {
			break
		}
		lt := EstimateTokens(line)
		if len(out) > 0 && toks+lt > maxTokens {
			break
		}
		if len(out) == 0 && lt > maxTokens {
			out = append(out, tokenPrefix(line, maxTokens))
			break
		}
		out = append(out, line)
		toks += lt
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// tokenPrefix is the longest prefix of s, in whole runes, that EstimateTokens
// counts within maxTokens.
func tokenPrefix(s string, maxTokens int) string {
	var ascii, other int
	for i, r := range s {
		if r < unicode.MaxASCII {
			ascii++
		} else {
			other++
		}
		if estimatedTokens(ascii, other) > maxTokens {
			return s[:i]
		}
	}
	return s
}
