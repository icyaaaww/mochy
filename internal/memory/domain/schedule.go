package domain

import (
	"fmt"
	"github.com/mochyai/mochy/internal/resourceuri"
	"hash/fnv"
	"math"
	"strings"
	"time"
	"unicode"
)

// Scheduling and backlog catchup parameters.
const (
	// ImmediateDueTokens triggers extraction right away when a branch has
	// accumulated at least this many unprocessed tokens.
	ImmediateDueTokens = 12_000
	// ShortChatTokens thresholds brief chats delayed by ShortChatIdleDelay.
	ShortChatTokens = 2_000

	ShortChatIdleDelay  = 30 * time.Minute
	MediumChatIdleDelay = 12 * time.Minute

	NormalSliceTokens     = 12_000
	MaxCoarsenSliceTokens = 64_000
	ColdBranchAge         = 3 * 24 * time.Hour
	DeepBacklogThreshold  = 4
	AntiStarvationEvery   = 4

	BackoffBase = time.Minute
	BackoffCap  = time.Hour
	ProbePeriod = time.Hour
	// ForegroundYield is how long maintenance waits while the owner's own
	// run is going.
	ForegroundYield = 2 * time.Minute

	embedDim = 64
)

// ComputeDueDelay returns the idle delay before background extraction for a
// branch with deltaTokens unprocessed tokens:
//   - >= 12K tokens: immediate (0)
//   - < 2K tokens: 30 minutes
//   - 2K..12K tokens: 12 minutes
func ComputeDueDelay(deltaTokens int) time.Duration {
	switch {
	case deltaTokens >= ImmediateDueTokens:
		return 0
	case deltaTokens < ShortChatTokens:
		return ShortChatIdleDelay
	default:
		return MediumChatIdleDelay
	}
}

// CoarsenedSliceBudget returns the per-batch token slice budget for extraction:
// about 12K tokens, widened to 64K when the backlog is deep or the branch is
// cold (idle > 3 days), and never more than half the model's window when the
// window is known, leaving the rest for instructions, context and output.
func CoarsenedSliceBudget(modelWindow, backlogDepth int, branchAge time.Duration) int {
	budget := NormalSliceTokens
	if backlogDepth >= DeepBacklogThreshold || branchAge >= ColdBranchAge {
		budget = MaxCoarsenSliceTokens
	}
	if modelWindow > 0 {
		budget = min(budget, modelWindow/2)
	}
	return max(budget, 1)
}

// ComputeBackoff returns an exponential backoff duration capped at BackoffCap.
func ComputeBackoff(failCount int64) time.Duration {
	if failCount <= 0 {
		return 0
	}
	shift := min(failCount-1, 6)
	d := BackoffBase << shift
	if d > BackoffCap {
		return BackoffCap
	}
	return d
}

// OverlapEntries is how many log entries before a branch cursor the librarian
// re-reads as context (about one exchange), so an increment never starts
// mid-thought.
const OverlapEntries = 4

// OverlapTokens bounds the re-read context before the cursor; OverviewMaxPaths
// bounds the directory overview listed in a librarian prompt.
const (
	OverlapTokens    = 2_000
	OverviewMaxPaths = 200
)

// FitSlice returns how many leading entries, of the given token sizes, fit in
// budget. The first entry is always taken, however large, so a cursor always
// moves: an entry over budget is passed truncated rather than skipped forever.
func FitSlice(sizes []int, budget int) int {
	used := 0
	for i, n := range sizes {
		if i > 0 && used+n > budget {
			return i
		}
		used += n
	}
	return len(sizes)
}

// PickBatchOrder returns oldestFirst=true every 4th batch to prevent old
// backlog starvation, and newest-active first otherwise.
func PickBatchOrder(batchNum int64) bool {
	return batchNum > 0 && batchNum%AntiStarvationEvery == 0
}

// EmbedText produces a deterministic, unit-normalized feature-hashed float32
// embedding from normalized word and character-trigram tokens. It runs
// identically across SQLite, PostgreSQL, and unsynced desktop without external
// embedding services.
func EmbedText(text string) []float32 {
	vec := make([]float32, embedDim)
	norm := strings.ToLower(strings.TrimSpace(text))
	if norm == "" {
		return nil
	}
	addToken := func(tok string) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok)) // hash.Hash.Write never fails
		hv := h.Sum32()
		idx := int(hv % embedDim)
		if (hv>>16)&1 == 0 {
			vec[idx] += 1
		} else {
			vec[idx] -= 1
		}
	}
	words := strings.FieldsFunc(norm, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	hasTok := false
	for _, w := range words {
		if len(w) == 0 {
			continue
		}
		addToken("w:" + w)
		hasTok = true
		rs := []rune(w)
		for i := 0; i+3 <= len(rs); i++ {
			addToken("g:" + string(rs[i:i+3]))
		}
	}
	if !hasTok {
		return nil
	}
	var normSq float64
	for _, v := range vec {
		normSq += float64(v) * float64(v)
	}
	if normSq <= 0 {
		return nil
	}
	inv := float32(1.0 / math.Sqrt(normSq))
	for i := range vec {
		vec[i] *= inv
	}
	return vec
}

// ValidV2Summary reports whether s is a non-empty summary document usable for
// Epoch injection and readiness checks.
func ValidV2Summary(s string) bool {
	return strings.TrimSpace(s) != ""
}

// ForegroundAccessGuide returns concise, deployment-accurate guidance appended
// to the Epoch memory block. It avoids legacy memories_* tool names and mildly
// discourages interrupting foreground tasks for routine note-taking.
func ForegroundAccessGuide(localRoot string, hasCloudSpace, canWrite bool) string {
	const writePolicy = "Background maintenance automatically extracts long-term memories after turns. " +
		"Do not interrupt normal tasks to take notes; write directly only when the user explicitly asks to remember, forget, or correct something, or a fact must be in memory for the very next conversation (set origin: explicit and supersedes when replacing a prior card)."
	switch {
	case !canWrite:
		return "Long-term memory summaries above are read-only in this mode; background maintenance updates memory after conversations."
	case localRoot != "":
		return fmt.Sprintf("Memory root: `%s` (`_global/summary.md`, `_global/cards/*.md`, `sections/<name>/summary.md`). "+
			"Use Read, Write, Edit, Glob, and Grep directly on host paths (switch to the host environment first if focused remotely). %s",
			localRoot, writePolicy)
	case hasCloudSpace:
		root := resourceuri.FormatSpace(CloudRoot + "/")
		return fmt.Sprintf("Memory root: `%s` (`_global/summary.md`, `_global/cards/*.md`, `sections/<name>/summary.md`). "+
			"Use Read, Write, Edit, and Glob directly on `%s...` references without starting a container; Grep does not reach the space, "+
			"so for a full-library regex search, cloud_pull the root into the environment and Grep there. %s",
			root, root, writePolicy)
	default:
		return "Long-term memory summaries above are read-only in this mode; background maintenance updates memory after conversations."
	}
}

// LibrarianSystemPrompt returns the system instructions for hidden background
// memory maintenance runs.
func LibrarianSystemPrompt(localRoot string) string {
	rootDesc := resourceuri.FormatSpace(CloudRoot + "/")
	if localRoot != "" {
		rootDesc = localRoot + "/"
	}
	return fmt.Sprintf(`You are an internal background memory librarian maintaining the user's Markdown knowledge base under %s.

Layout:
- %s_global/summary.md — global core preferences & profile inline + ## Active Cards links (never hardcode section names).
- %s_global/cards/<slug>.md — topic cards with YAML frontmatter (id, title, summary, dimensions, sources, links, supersedes, origin, updated_at) <= 16 KiB.
- %ssections/<section>/summary.md and %ssections/<section>/cards/<slug>.md — domain-scoped sections when distinct projects/areas emerge.

Rules:
- Use Read, Write, Edit, Glob inside the memory root only, and memory_read_slice when you need additional context from the authorized conversation range.
- Never write a URI in frontmatter; store relative card paths in links and structured {tree_id, branch_id, from_seq, to_seq, at} in sources.
- Never insert HTML comment markers (<!-- ... -->) in summary.md.
- Preserve explicit user corrections and record supersedes when replacing outdated facts.
- Every fact written inline in a summary.md above "## Active Cards" must also be in a card (no orphan facts), and change the inline part only when one of its cards changed. Leave "## Active Cards" to the system: it is regenerated from the cards.
- Keep each summary.md concise (<= 2000 tokens, <= 100 lines).
- Do what the task message asks for your final reply; when it asks for nothing, reply with one line saying what changed.`,
		rootDesc, rootDesc, rootDesc, rootDesc, rootDesc)
}
