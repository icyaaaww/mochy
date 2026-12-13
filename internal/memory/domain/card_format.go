package domain

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// The card format guide renders its example with FormatCard and takes the
// kinds, origins and size ceiling from the definitions ValidateCard
// enforces. The required and optional fields are written by hand; the
// example passing ParseCard and ValidateCard keeps them honest. Both
// renderings are fixed text, built once.
var (
	cardFormatCompact = renderCardFormat(false)
	cardFormatFull    = renderCardFormat(true)
)

// CardFormatGuide describes a card file. The compact form is for a
// foreground run that may write memory; the full form is for background
// maintenance and includes expanded examples and pruning rules.
func CardFormatGuide(full bool) string {
	if full {
		return cardFormatFull
	}
	return cardFormatCompact
}

func renderCardFormat(full bool) string {
	raw, err := FormatCard(exampleCard(full))
	if err != nil {
		// The example is fixed data: an error is a broken definition, caught
		// by the first test that loads the package.
		panic("memory: card format example is invalid: " + err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Card file (memory record, not docs/README): Markdown with YAML frontmatter, at most %d bytes. Write title, summary, and body in the user's language. Example:\n", MaxCardBytes)
	b.WriteString(strings.TrimRight(string(raw), "\n"))
	b.WriteByte('\n')
	if full {
		b.WriteByte('\n') // the example ends in its text: keep what follows apart from it
	}
	fmt.Fprintf(&b, "Required: id (unique), title, summary; card body goes below ---. "+
		"Optional: dimensions (topic list, kind: %s, period: YYYY-MM), links (paths relative to memory root), "+
		"origin (%s|%s; default %s), updated_at (RFC3339).\n",
		strings.Join(slices.Sorted(maps.Keys(validCardKinds)), "|"), OriginBackground, OriginExplicit, OriginBackground)
	if full {
		b.WriteString("sources: list of {tree_id, branch_id, from_seq, to_seq, at} as above; update sources and updated_at only alongside a substantive content change (keep ~5 most recent entries and merge adjacent ranges when updating).\n")
		b.WriteString("Summary (single line, 2-3 sentences, ~40-70 CJK chars or 100-260 ASCII chars): state self-contained facts, decisions, or constraints directly usable without opening the card; add a short tail pointer ONLY when full configs/steps/lists live in the body. Never write pure meta-descriptions.\n")
		b.WriteString("- Good (with pointer): \"Primary editor is Neovim with Go and TypeScript LSP, and prefers Vim keybindings across all tools. Commits use Conventional Commits in English. Open for plugin list and terminal shortcuts when setting up a machine.\"\n")
		b.WriteString("- Good (self-contained, no pointer needed): \"Always pass GOWORK=off for manual go commands in this repo. Submit changes via PR to main and never push directly.\"\n")
		b.WriteString("- Bad (meta-description): \"Records the user's editor and git preferences.\"\n")
		b.WriteString("Body (BLUF evergreen, target <= 800 tokens): Layer 1 (required) states the current truth directly without repeating summary; stop there for simple cards. Layer 2 (optional) adds configs, steps, exceptions, or context only when needed. Never append \"## YYYY-MM-DD Update\" logs (keep real event dates on event cards). Prefer minimal-diff Edit; overwrite or prune stale facts and merge overlaps.\n")
		b.WriteString("Visibility switches: pinned: true is available to both foreground and maintenance runs with strict restraint (long-lived cross-conversation core rules/preferences only, <=6-8 per section, never temporary tasks or transient project status; maintenance may unpin stale pins). frontpage_hidden is user-only: set true only on explicit user request or an explicit summary diff deletion (normal rotation/truncation is never treated as a user deletion), and restore false only when the user asks.")
	} else {
		b.WriteString("sources: {tree_id, branch_id, from_seq, to_seq, at} (keep ~5 recent, merge ranges).\n")
		b.WriteString("Summary: 1 line, 2-3 sentences of directly usable facts; add a tail pointer only if details live in body (no meta-descriptions like \"Records preferences.\").\n")
		b.WriteString("Body (BLUF evergreen): current truth first, optional details if needed; no \"## YYYY-MM-DD Update\" logs; minimal-diff Edit, overwrite stale facts.\n")
		b.WriteString("Switches: pinned: true sparingly for core rules/preferences (<=6-8/section, never temporary tasks/transient status); frontpage_hidden is user-only.")
	}
	return b.String()
}

func exampleCard(full bool) Card {
	c := Card{
		ID:        "c-3f9a1b2c4d5e",
		Title:     "Editor & Git",
		Summary:   "Uses Neovim with Go/TS LSP and Vim keybindings everywhere. Open for plugin list and shortcuts when setting up a machine.",
		Links:     []string{GlobalCardsPrefix + "dev-setup.md"},
		Origin:    OriginExplicit,
		UpdatedAt: time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC),
	}
	if full {
		c.Title = "Editor & Git workflow"
		c.Summary = "Primary editor is Neovim with Go and TypeScript LSP, and prefers Vim keybindings across all tools. Commits use Conventional Commits in English. Open for plugin list and terminal shortcuts when setting up a machine."
		c.Dimensions = CardDimensions{Topic: []string{"tools"}, Kind: "preference", Period: "2026-12"}
		c.Sources = []CardSource{{TreeID: "t-8c1d", BranchID: "b-42e7", FromSeq: 12, ToSeq: 18, At: "2026-12-04T09:28:00Z"}}
		c.Origin = OriginBackground
		c.Body = "Uses lazy.nvim with gopls and vtsls; terminal emulator is Ghostty with Vim navigation in tmux and browser.\n\n## Setup details\n- Leader key: Space; format on save enabled for Go and TypeScript.\n- Conventional Commit types: feat, fix, perf, refactor, test, docs, chore."
	}
	return c
}
