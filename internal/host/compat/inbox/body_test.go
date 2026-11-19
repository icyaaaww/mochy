package inbox

import (
	"net/http"
	"strings"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// The old POST route read at most 32 MiB (twice the largest item) and the
// PATCH route 1 KiB; the sizes are written out so that a changed bound fails here.
func TestInboxBodyCaps(t *testing.T) {
	for _, route := range []struct {
		method, path, body string
		cap, status        int
	}{
		{http.MethodPost, "/v1/sessions/b1/inbox", `{"role":"user","content":[{"type":"text","text":"hello"}]}`, 32 << 20, 201},
		{http.MethodPatch, "/v1/sessions/b1/inbox/7", `{"deliver":"now"}`, 1 << 10, 200},
	} {
		t.Run(route.method, func(t *testing.T) {
			for _, n := range []int{route.cap, route.cap + 1} {
				f := newFake()
				f.items = append(f.items, item(t, 7, inboxdomain.Turn, "k7", "draft"))
				rec := f.serve(t, route.method, route.path, strings.Repeat(" ", n-len(route.body))+route.body)
				want := route.status
				if n > route.cap {
					want = http.StatusBadRequest
				}
				if rec.Code != want {
					t.Fatalf("%d bytes: %d %s", n, rec.Code, rec.Body)
				}
				if n > route.cap && (len(f.sent) != 0 || len(f.takeOver) != 0) {
					t.Fatalf("rejected body caused writes: sent %v, takeOver %v", f.sent, f.takeOver)
				}
			}
		})
	}
}
