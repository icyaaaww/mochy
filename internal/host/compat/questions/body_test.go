package questions

import (
	"net/http"
	"strings"
	"testing"
)

// The old routes read at most 64 KiB; the size is written out so that a changed bound fails here.
func TestQuestionBodyCaps(t *testing.T) {
	const maxBody = 64 << 10
	for _, route := range []struct {
		path, body string
		status     int
	}{
		{"answer", `{"answers":[{"selected":["MySQL"]},{"selected":[],"other":"Chat"}]}`, 200},
		{"presence", `{"client":"tab","watching":true}`, 204},
	} {
		t.Run(route.path, func(t *testing.T) {
			for _, n := range []int{maxBody, maxBody + 1} {
				w := newWorld()
				rec := serve(w, nil, "alice", http.MethodPost, "/v1/sessions/b1/questions/call_1/"+route.path, strings.Repeat(" ", n-len(route.body))+route.body)
				want, calls := route.status, 1
				if n > maxBody {
					want, calls = http.StatusBadRequest, 0
				}
				if rec.Code != want || len(w.calls) != calls {
					t.Fatalf("%d bytes: %d %s, calls %v", n, rec.Code, rec.Body, w.calls)
				}
			}
		})
	}
}
