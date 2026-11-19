package domain

import (
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// titleRunes bounds an auto title taken from a user message.
const titleRunes = 15

// AutoTitle is the title the first committed user turn with text gives an
// untitled branch: its first 15 runes, plus "..." when longer. ok is
// false when cs holds no such turn; injections and notices never name a
// tree (old internal/data/conversation_repo.go:578-614).
func AutoTitle(cs []wire.Committed) (Title, bool) {
	for _, c := range cs {
		n, ok := c.Entry.(wire.Node)
		if !ok || !IsTurn(n) {
			continue
		}
		var b strings.Builder
		for _, p := range n.Parts {
			if t, ok := p.(wire.Text); ok {
				b.WriteString(t.Text)
			}
		}
		if b.Len() == 0 {
			continue
		}
		text := b.String()
		if r := []rune(text); len(r) > titleRunes {
			text = string(r[:titleRunes]) + "..."
		}
		return Title{Text: text, Source: wire.TitleAuto}, true
	}
	return Title{}, false
}
