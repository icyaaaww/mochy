package prefs

import (
	"net/http"
	"strings"
	"testing"
)

// The old route read at most 4096 bytes; the size is written out so that a changed bound fails here.
func TestPreferencesBodyCap(t *testing.T) {
	const maxBody = 4096
	const body = `{"memory_enabled":true}`
	for _, n := range []int{maxBody, maxBody + 1} {
		f := newFake()
		rec := put(t, router(f.deps(false)), "alice", strings.Repeat(" ", n-len(body))+body)
		want, calls := http.StatusOK, 1
		if n > maxBody {
			want, calls = http.StatusBadRequest, 0
		}
		if rec.Code != want || len(f.setCalls()) != calls {
			t.Fatalf("%d bytes: %d %s, calls %v", n, rec.Code, rec.Body, f.setCalls())
		}
	}
}
