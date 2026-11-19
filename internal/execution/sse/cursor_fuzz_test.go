package sse_test

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/execution/sse"
	"github.com/mochyai/mochy/internal/kernel"
)

// FuzzParseCursor: Last-Event-ID is client input. Whatever it holds, the
// parse never panics and either gives a cursor with no negative part or
// ErrInvalidCursor and the zero cursor; a cursor the server formats parses
// back to itself.
func FuzzParseCursor(f *testing.F) {
	for _, s := range []string{"", "3.17", "0.0", "3", "a.1", "1.-1", "+1.2", "1.2.3", " 1.2", ".", "1.", ".1", "9223372036854775808.1", "-0.0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := sse.ParseCursor(s)
		if err != nil {
			if !errors.Is(err, domain.ErrInvalidCursor) || c != (kernel.Cursor{}) {
				t.Fatalf("ParseCursor(%q) = %v, %v; want ErrInvalidCursor and the zero cursor", s, c, err)
			}
			return
		}
		if c.Gen < 0 || c.Offset < 0 {
			t.Fatalf("ParseCursor(%q) = %v: a negative part", s, c)
		}
		if back, err := sse.ParseCursor(sse.FormatCursor(c)); err != nil || back != c {
			t.Fatalf("FormatCursor(%v) = %q parses to %v, %v", c, sse.FormatCursor(c), back, err)
		}
	})
}
