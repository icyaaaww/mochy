package domain

import (
	"errors"
	"strings"
	"testing"
)

// Old model_handler.go:103-106 and provider_handler.go:120-123 take any
// non-empty id; a control character, which breaks URLs and logs, is the
// one the server keeps refusing.
func TestParseClientKey(t *testing.T) {
	for _, k := range []string{"gpt-4", "vendor/x", "gpt-4o ", " lead", strings.Repeat("k", 300), "模型"} {
		if got, err := ParseClientKey(k); err != nil || got != k {
			t.Errorf("ParseClientKey(%q) = %q, %v", k, got, err)
		}
	}
	for _, k := range []string{"", "a\nb", "tab\t", "del\x7f"} {
		if _, err := ParseClientKey(k); !errors.Is(err, ErrInvalidClientKey) {
			t.Errorf("ParseClientKey(%q) = %v, want ErrInvalidClientKey", k, err)
		}
	}
}
