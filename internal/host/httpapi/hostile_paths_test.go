package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// Whatever spelling a request gives its path, it gets only what the clean
// spelling would get: without a credential the API is never reached, nothing
// answers with a server error, a redirect stays on this host, and the API's
// own answer comes only from the clean spelling of its route.
func TestHostilePathsNeverSkipTheGate(t *testing.T) {
	paths := []string{
		"/api/../v1/x",
		"/api/%2e%2e/v1/x",
		"/api//v1/x",
		"//api/v1/x",
		"/api/v1%2fx",
		"/api/v1%2Fx",
		"/api/v1/x%00",
		"/api/v1/x/../x",
		"/api/v1/x;a=b",
		"/api/v1/x%2f",
		"/API/v1/x",
		"/api",
		"/api/",
		"/api/v1/" + strings.Repeat("a", 64<<10),
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete, "PROPFIND"}
	for _, method := range methods {
		for _, p := range paths {
			name := method + " " + p[:min(len(p), 40)]
			var hits int
			h := apiEnv{frontend: site}.handler(&hits)
			anon := serve(h, method, p, false)
			if hits != 0 {
				t.Errorf("%s without a credential reached the API %d times", name, hits)
			}
			if anon.Code >= 500 {
				t.Errorf("%s without a credential = %d", name, anon.Code)
			}
			authed := serve(h, method, p, true)
			if authed.Code >= 500 {
				t.Errorf("%s with a credential = %d", name, authed.Code)
			}
			for _, rec := range []string{anon.Header().Get("Location"), authed.Header().Get("Location")} {
				if rec != "" && (!strings.HasPrefix(rec, "/") || strings.HasPrefix(rec, "//")) {
					t.Errorf("%s redirects to %q, off this host's paths", name, rec)
				}
			}
			if strings.Contains(authed.Body.String(), "path=") {
				t.Errorf("%s was answered by the API route: %q", name, authed.Body.String())
			}
		}
	}

	// The control: the clean spelling is answered by the API, so the check
	// above can fail.
	var hits int
	h := apiEnv{frontend: site}.handler(&hits)
	if rec := serve(h, http.MethodGet, "/api/v1/x", true); rec.Body.String() != "path=/v1/x" {
		t.Fatalf("GET /api/v1/x = %d %q, want the API's answer", rec.Code, rec.Body.String())
	}
}
