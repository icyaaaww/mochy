package domain

import "strings"

// textSeparator keeps the boundary between a message's text parts.
const textSeparator = "\n\n"

// JoinText is a message's text parts as one text: the non-empty parts in
// order, a blank line between them.
func JoinText(parts []string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, textSeparator)
}
