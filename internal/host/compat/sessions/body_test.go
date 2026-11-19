package sessions

import (
	"net/http"
	"strings"
	"testing"
)

// The pin and the machine mount read at most 4 KiB, as the old routes did:
// a body of exactly that size is taken, one byte more is the old 400 and
// changes nothing.
func TestSessionBodyCaps(t *testing.T) {
	const limit = 4 << 10
	for _, route := range []struct {
		name, method, path, body string
		status                   int
		changed                  func(*world) bool
	}{
		{"pin", http.MethodPatch, "/v1/sessions/b1", `{"pinned":true}`, http.StatusNoContent,
			func(w *world) bool { return w.pinned["b1"] }},
		{"mount", http.MethodPut, "/v1/sessions/b1/machine", `{"machine_id":"m1"}`, http.StatusOK,
			func(w *world) bool { return w.mounted["b1"] == "m1" }},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, n := range []int{limit, limit + 1} {
				w := newWorld(t)
				code := w.do(route.method, route.path, strings.Repeat(" ", n-len(route.body))+route.body, nil)
				want := route.status
				if n > limit {
					want = http.StatusBadRequest
				}
				if code != want || route.changed(w) != (n <= limit) {
					t.Fatalf("%d bytes: %d, changed %t", n, code, route.changed(w))
				}
			}
		})
	}
}
