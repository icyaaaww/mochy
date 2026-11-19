package activity

import (
	"net/http"
	"strings"
	"testing"
)

// The old routes read at most 64 KiB; the size is written out so that a changed bound fails here.
func TestReadMarkBodyLimit(t *testing.T) {
	const maxBody = 64 << 10
	for _, tc := range []struct{ method, prefix, suffix string }{{http.MethodPut, `{"read":true,"padding":"`, `"}`}, {http.MethodPost, `{"run_ids":[],"padding":"`, `"}`}} {
		for _, size := range []int{maxBody, maxBody + 1} {
			f := newFake()
			body := tc.prefix + strings.Repeat("x", size-len(tc.prefix)-len(tc.suffix)) + tc.suffix
			rec := serve(t, f.deps(), tc.method, "/v1/sessions/b1/read", body)
			if size > maxBody {
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("%s over cap = %d %s", tc.method, rec.Code, rec.Body.String())
				}
			} else if want := map[string]int{http.MethodPost: http.StatusNoContent, http.MethodPut: http.StatusOK}[tc.method]; rec.Code != want {
				t.Fatalf("%s at cap = %d %s", tc.method, rec.Code, rec.Body.String())
			}
		}
	}
}
