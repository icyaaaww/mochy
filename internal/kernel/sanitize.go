package kernel

import (
	"bytes"
	"strings"
)

var nulEscape = []byte(`\u0000`)

// SanitizeText replaces NUL bytes (U+0000) with U+FFFD. PostgreSQL text and
// jsonb reject NUL (22P05), a failure no retry can fix, so every stored text
// goes through this.
func SanitizeText(s string) string {
	return strings.ReplaceAll(s, "\x00", "�")
}

// SanitizeJSON replaces each \u0000 escape in JSON text with U+FFFD. Escapes
// are walked in pairs, so an escaped backslash followed by the text u0000
// (content that mentions the escape) is kept. b is returned unchanged when it
// holds no such escape.
func SanitizeJSON(b []byte) []byte {
	if !bytes.Contains(b, nulEscape) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] != '\\' || i+1 == len(b):
			out = append(out, b[i])
		case bytes.HasPrefix(b[i:], nulEscape):
			out = append(out, "�"...)
			i += len(nulEscape) - 1
		default:
			out = append(out, b[i], b[i+1])
			i++
		}
	}
	return out
}
