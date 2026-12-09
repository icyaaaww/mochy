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
	EpochMaxTokens               = 5200
	EpochMaxLines                = 200
	SummaryMaxTokens             = 3200
	SummaryMaxLines              = 100
	MaxRenderedCardSummaryTokens = 110
	MaxRenderedCardTitleTokens   = 32
	SectionsListMaxToks          = 300
	EpisodeMaxTokens             = 800

	ActiveCardsHeading       = "## Active Cards"
	AvailableSectionsHeading = "## Available Sections"

	maxPinnedSlots   = 8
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
		entry   CardEntry
		score   float64
		recent  bool
		pinned  bool
		recency time.Time
	}
	var pinnedList, rest []scored
	superseded := Superseded(cards)
	clampNow := func(t time.Time) time.Time {
		if !t.IsZero() && t.After(now) {
			return now
		}
		return t
	}
	for _, c := range cards {
		st := stats[c.RelPath]
		if c.Card.FrontpageHidden || superseded[c.Card.ID] {
			continue
		}
		heat := float64(st.ReadCount) + 2.0*float64(st.CitedCount) + 1.0
		// Future card timestamps never gain decay immunity: when stored stats
		// carry a grounded timestamp, prefer it over a future UpdatedAt, and
		// clamp all effective timestamps to <= now.
		cardUpdated := c.Card.UpdatedAt
		if cardUpdated.After(now) {
			if st.LastUsedAt != nil {
				cardUpdated = clampNow(*st.LastUsedAt)
			} else if !st.CreatedAt.IsZero() {
				cardUpdated = clampNow(st.CreatedAt)
			} else {
				cardUpdated = now
			}
		}
		refTime := cardUpdated
		if st.LastUsedAt != nil {
			lu := clampNow(*st.LastUsedAt)
			if lu.After(refTime) {
				refTime = lu
			}
		}
		if refTime.IsZero() && !st.CreatedAt.IsZero() {
			refTime = clampNow(st.CreatedAt)
		}
		refTime = clampNow(refTime)
		ageDays := 0.0
		if !refTime.IsZero() && now.After(refTime) {
			ageDays = now.Sub(refTime).Hours() / 24.0
		}
		decay := 1.0 / (1.0 + ageDays/decayHalfLifeDay)
		sc := heat * decay
		if math.IsNaN(sc) || math.IsInf(sc, 0) {
			sc = 0
		}
		created := cardUpdated
		if !st.CreatedAt.IsZero() {
			created = clampNow(st.CreatedAt)
		}
		created = clampNow(created)
		isRecent := !created.IsZero() && now.Sub(created) <= recentCardWindow && now.Sub(created) >= 0
		item := scored{entry: c, score: sc, recent: isRecent, pinned: c.Card.Pinned, recency: created}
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
	if len(pinnedList) > maxPinnedSlots {
		// Guardrail: at most maxPinnedSlots cards occupy the guaranteed pinned
		// zone so excessive pinning cannot starve active/recent rotation.
		// Overflow pinned cards compete fairly by heat * time_decay in the
		// remaining pool alongside non-pinned cards.
		rest = append(rest, pinnedList[maxPinnedSlots:]...)
		pinnedList = pinnedList[:maxPinnedSlots]
	}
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
		if !a.recency.Equal(b.recency) {
			if a.recency.After(b.recency) {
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

// CardOnlySummary strips any legacy N-1 inline prose above "## Active Cards",
// returning only the card-list portion of a summary. For card-only summaries
// produced by RenderSummary, CardOnlySummary returns the input unchanged.
func CardOnlySummary(content string) string {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == ActiveCardsHeading {
			return strings.Join(lines[i:], "\n")
		}
	}
	return ""
}

// RenderSummary deterministically renders a card-only markerless summary.md
// (zero HTML comments, pinned cards first as ordered by SelectActiveCards)
// under maxTokens and maxLines.
func RenderSummary(activeCards []CardEntry, maxTokens, maxLines int) string {
	if maxTokens <= 0 {
		maxTokens = SummaryMaxTokens
	}
	if maxLines <= 0 {
		maxLines = SummaryMaxLines
	}
	if len(activeCards) == 0 {
		return ""
	}

	var b strings.Builder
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
		return ""
	}
	return b.String()
}

var cardTitleEscaper = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)

func formatActiveCardLine(c CardEntry) string {
	title := collapseSingleLine(c.Card.Title)
	if title == "" {
		title = c.RelPath
	}
	title = truncateToTokensWithEllipsis(title, MaxRenderedCardTitleTokens)
	title = cardTitleEscaper.Replace(title)
	sum := collapseSingleLine(c.Card.Summary)
	sum = truncateToTokensWithEllipsis(sum, MaxRenderedCardSummaryTokens)
	if sum == "" {
		return fmt.Sprintf("- [%s](%s)", title, c.RelPath)
	}
	return fmt.Sprintf("- [%s](%s) — %s", title, c.RelPath, sum)
}

func collapseSingleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// truncateToTokensWithEllipsis truncates s on UTF-8 rune boundaries so that
// the returned string (including the trailing "…" when truncated) fits within
// maxTokens estimated tokens.
func truncateToTokensWithEllipsis(s string, maxTokens int) string {
	if s == "" || maxTokens <= 0 || EstimateTokens(s) <= maxTokens {
		return s
	}
	const ellipsis = "…"
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRightFunc(string(runes[:mid]), unicode.IsSpace) + ellipsis
		if EstimateTokens(cand) <= maxTokens {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ellipsis
	}
	return strings.TrimRightFunc(string(runes[:lo]), unicode.IsSpace) + ellipsis
}

// AssembleEpochSummary deterministically combines the global summary, the
// summaries of the sections named in pinned, the dynamically built
// Available Sections (<= 300 tokens, trimmed further if needed so tailText
// stays <= 800 tokens even with very long host root paths) and the access
// guide under the global Epoch cap (<= 5,200 tokens and <= 200 lines). A
// pinned section whose summary made it in is not listed among the available
// ones; one without a summary, or left with no room for a line of it, stays
// listed.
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
	const tailMaxTokens = 800
	trimmedGuide := strings.TrimSpace(rootGuide)
	mapBudget := SectionsListMaxToks
	if trimmedGuide != "" {
		mapBudget = min(SectionsListMaxToks, max(tailMaxTokens-lineTokens(trimmedGuide), 0))
	}
	full := sectionMap(sections, sections, withMap, mapBudget, EpochMaxLines)
	tailText := joinBlocks(full, trimmedGuide)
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
	if tail := joinBlocks(list, trimmedGuide); tail != "" {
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
	case !withMap || maxTokens <= 0 || maxLines <= 0:
		return ""
	case len(all) == 0:
		empty := AvailableSectionsHeading + "\n" + NoSectionsLine
		if lineTokens(empty) > maxTokens || countLines(empty) > maxLines {
			return ""
		}
		return empty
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
