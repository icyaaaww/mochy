//go:build darwin || linux || windows

package hostexec

import (
	"os"
	"testing"
)

// A segment deleted between the listing and the read is listed again: the
// read starts at the oldest segment still there instead of failing.
func TestReadOutRelistsDeletedSegment(t *testing.T) {
	rec := t.TempDir()
	for start, data := range map[int64]string{0: "aaaa", 4: "bbbb", 8: "cc"} {
		if err := os.WriteFile(segPath(rec, start), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	starts, size, err := outState(rec)
	if err != nil || len(starts) != 3 || size != 10 {
		t.Fatalf("outState: starts %v, size %d, %v", starts, size, err)
	}
	if err := prune(segPath(rec, 0)); err != nil {
		t.Fatal(err)
	}
	data, from, err := readOut(rec, starts, 0, 100, size)
	if err != nil || from != 4 || string(data) != "bbbb" {
		t.Fatalf("readOut after the oldest segment went: %q from %d, %v; want \"bbbb\" from 4", data, from, err)
	}
}
