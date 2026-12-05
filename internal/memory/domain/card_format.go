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
// foreground run that may write memory: its example has no sources, which
// take several lines each, and one line states their shape instead. The full
// form is for the librarian and shows a complete card.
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
	fmt.Fprintf(&b, "Card file: Markdown with YAML frontmatter, at most %d bytes. Example:\n", MaxCardBytes)
	b.WriteString(strings.TrimRight(string(raw), "\n"))
	b.WriteByte('\n')
	if full {
		b.WriteByte('\n') // the example ends in its text: keep what follows apart from it
	}
	fmt.Fprintf(&b, "Required: id (unique), title, summary; the card's text goes below the closing ---. "+
		"Optional: dimensions (topic list, kind: %s, period: YYYY-MM), links (paths relative to the memory root), "+
		"supersedes (ids of the cards this one replaces), origin (%s or %s; default %s), updated_at (RFC3339).\n",
		strings.Join(slices.Sorted(maps.Keys(validCardKinds)), "|"), OriginBackground, OriginExplicit, OriginBackground)
	if full {
		b.WriteString("sources: one entry per conversation range the card draws on, as in the example. ")
	} else {
		b.WriteString("sources: a list of {tree_id, branch_id, from_seq, to_seq, at}, one per conversation range the card draws on. ")
	}
	b.WriteString("pinned and frontpage_hidden are the user's switches: keep them as they are.")
	return b.String()
}

func exampleCard(full bool) Card {
	c := Card{
		ID:        "c-3f9a1b2c4d5e",
		Title:     "Editor preference",
		Summary:   "Edits code in Neovim.",
		Links:     []string{GlobalCardsPrefix + "dev-setup.md"},
		Origin:    OriginExplicit,
		UpdatedAt: time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC),
	}
	if full {
		c.Dimensions = CardDimensions{Topic: []string{"tools"}, Kind: "preference", Period: "2026-12"}
		c.Sources = []CardSource{{TreeID: "t-8c1d", BranchID: "b-42e7", FromSeq: 12, ToSeq: 18, At: "2026-12-04T09:28:00Z"}}
		c.Supersedes = []string{"c-0a1b2c3d4e5f"}
		c.Origin = OriginBackground
		c.Body = "Uses Neovim with LSP for Go and TypeScript; asked for Vim keybindings in every tool."
	}
	return c
}
