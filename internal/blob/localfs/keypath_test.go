package localfs

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/blob"
)

func TestKeyPath(t *testing.T) {
	tests := []struct{ key, path string }{
		{"a", "obj/fa"},
		{"a/b", "obj/da/fb"},
		{"A", "obj/f%41"},
		{"con", "obj/fcon"},
		{"a b/x_y-z", "obj/da%20b/fx_y-z"},
		{"%2F", "obj/f%252%46"},
		{"文", "obj/f%e6%96%87"},
	}
	for _, tt := range tests {
		got, err := keyPath(tt.key)
		if err != nil || got != tt.path {
			t.Fatalf("keyPath(%q) = %q, %v; want %q", tt.key, got, err, tt.path)
		}
		back, ok := keyOf(got)
		if !ok || back != tt.key {
			t.Fatalf("keyOf(%q) = %q, %v; want %q", got, back, ok, tt.key)
		}
	}
	if _, err := keyPath("a/../b"); !errors.Is(err, blob.ErrInvalidKey) {
		t.Fatalf("keyPath of a dot segment = %v, want ErrInvalidKey", err)
	}
}

// keyOf rejects every name keyPath cannot produce, so stray files never
// surface as keys that fail to round-trip.
func TestKeyOfForeignNames(t *testing.T) {
	for _, p := range []string{
		"obj/a",     // no leaf prefix
		"obj/fa/fb", // leaf prefix on a directory
		"obj/da",    // directory prefix on a leaf
		"obj/fA",    // upper case is always escaped
		"obj/f%4",   // truncated escape
		"obj/f%zz",  // not hex
		"obj/f%61",  // escape of a plain byte
		"obj/f%4A",  // upper-case hex
		"tmp/fa",    // outside obj
		"obj/f",     // empty key
		"obj/f%2e",  // the "." key
	} {
		if k, ok := keyOf(p); ok {
			t.Fatalf("keyOf(%q) = %q, want rejected", p, k)
		}
	}
}
