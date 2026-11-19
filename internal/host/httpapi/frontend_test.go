package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mochyai/mochy/internal/identity"
)

// granting is a provider implementing identity.BrowserGrant; it grants a
// cookie unless refuse is set.
type granting struct {
	provider
	refuse error
}

func (g granting) Grant(w http.ResponseWriter, _ *http.Request) error {
	if g.refuse != nil {
		return g.refuse
	}
	http.SetCookie(w, &http.Cookie{Name: "launch", Value: "v", HttpOnly: true})
	return nil
}

var site = fstest.MapFS{
	"index.html":    {Data: []byte("<html>app</html>")},
	"assets/app.js": {Data: []byte("js")},
}

func TestHealth(t *testing.T) {
	var hits int
	before := time.Now().Unix()
	rec := serve(apiEnv{}.handler(&hits), "GET", "/api/health", false)
	var got health
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("GET /api/health = %d %q (%v)", rec.Code, rec.Body.String(), err)
	}
	if got.Status != "healthy" || got.Version != "abc123" || got.Timestamp < before || got.Timestamp > time.Now().Unix() {
		t.Fatalf("health %+v, want healthy, abc123 and the current unix second", got)
	}
	if hits != 0 {
		t.Fatal("health reached the API")
	}
}

func TestAPIUnknownPathIsTheAPIsAnswer(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": "NOT_FOUND"})
	})
	rec := serve(apiEnv{api: api, frontend: site}.handler(nil), "GET", "/api/nope", true)
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 404 || body["code"] != "NOT_FOUND" {
		t.Fatalf("GET /api/nope = %d %q, want the JSON 404, never index.html", rec.Code, rec.Body.String())
	}
}

func TestFrontend(t *testing.T) {
	cases := []struct {
		name, method, path string
		idp                identity.Provider
		code               int
		body, cookie       string
	}{
		{"spa route", "GET", "/chat/abc", granting{}, 200, "<html>app</html>", "launch"},
		{"root", "GET", "/", granting{}, 200, "<html>app</html>", "launch"},
		{"index by name", "GET", "/index.html", granting{}, 200, "<html>app</html>", "launch"},
		{"asset", "GET", "/assets/app.js", granting{}, 200, "js", ""},
		{"no grant provider", "GET", "/chat/abc", provider{}, 200, "<html>app</html>", ""},
		{"grant refused", "GET", "/chat/abc", granting{refuse: identity.ErrRejected}, 403, "", ""},
		{"grant undetermined", "GET", "/chat/abc", granting{refuse: errors.New("x")}, 503, "", ""},
		{"post outside api", "POST", "/chat/abc", granting{}, 404, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hits int
			rec := serve(apiEnv{idp: c.idp, frontend: site}.handler(&hits), c.method, c.path, false)
			if rec.Code != c.code || (c.body != "" && rec.Body.String() != c.body) {
				t.Fatalf("%s %s = %d %q, want %d %q", c.method, c.path, rec.Code, rec.Body.String(), c.code, c.body)
			}
			var names []string
			for _, ck := range rec.Result().Cookies() {
				names = append(names, ck.Name)
			}
			if (c.cookie == "" && len(names) != 0) || (c.cookie != "" && (len(names) != 1 || names[0] != c.cookie)) {
				t.Fatalf("cookies %v, want %q", names, c.cookie)
			}
			if hits != 0 {
				t.Fatal("frontend path reached the API")
			}
		})
	}
}

// An open /api stream request sees its ctx cancelled with cause
// http.ErrServerClosed when Drain closes.
func TestDrainCancelsAPIStreams(t *testing.T) {
	drain := make(chan struct{})
	entered, cause := make(chan struct{}), make(chan error, 1)
	api := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		cause <- context.Cause(r.Context())
	})
	h := apiEnv{api: api, drain: drain}.handler(nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(h, "GET", "/api/v1/sessions/b1/events", true)
	}()
	<-entered
	close(drain)
	<-done
	if err := <-cause; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("cause %v, want http.ErrServerClosed", err)
	}
}

// A request to the old routes that arrives after Drain closes has its
// connection dropped, as when the old server's process exited: never a
// 5xx, and never an answer that reads as a success.
func TestDrainAbortsAPIRequestsAfterClose(t *testing.T) {
	drain := make(chan struct{})
	close(drain)
	h := apiEnv{api: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request arriving during the drain reached the handler")
	}), drain: drain}.handler(nil)
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		serve(h, "GET", "/api/v1/x", true)
	}()
	if recovered != http.ErrAbortHandler {
		t.Fatalf("late request recovered %v, want http.ErrAbortHandler (its connection dropped)", recovered)
	}
}

// An ordinary /api request already in flight when Drain closes completes
// normally: only streams follow the drain.
func TestDrainLetsInFlightAPIRequestFinish(t *testing.T) {
	drain := make(chan struct{})
	inCtx, release, entered := make(chan context.Context, 1), make(chan struct{}), make(chan struct{})
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inCtx <- r.Context()
		close(entered)
		<-release
		writeJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	})
	h := apiEnv{api: api, drain: drain}.handler(nil)
	rec := make(chan *httptest.ResponseRecorder, 1)
	go func() { rec <- serve(h, "GET", "/api/v1/x", true) }()
	ctx := <-inCtx
	<-entered
	close(drain)
	// The drain's cancel runs on its own goroutine, so give it a bounded
	// chance to reach an ordinary request it must leave alone.
	select {
	case <-ctx.Done():
		t.Fatal("the drain cancelled an ordinary in-flight request")
	case <-time.After(time.Second):
	}
	close(release)
	r := <-rec
	if r.Code != http.StatusOK || r.Body.String() != "{\"ok\":\"yes\"}\n" {
		t.Fatalf("in-flight request = %d %q, want the handler's answer", r.Code, r.Body.String())
	}
}

// A native stream mount is released by the drain too; a REST mount is not
// wrapped.
func TestDrainCancelsStreamMounts(t *testing.T) {
	drain := make(chan struct{})
	cause := make(chan error, 1)
	stream := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		cause <- context.Cause(r.Context())
	})
	close(drain)
	h := New(Config{Identity: provider{}, Rest: tag("rest"), Stream: tag("stream"),
		Drain: drain, Mounts: []Mount{{Pattern: "GET /v1/executions/{id}/events", Handler: stream, Stream: true}}})
	serve(h, "GET", "/v1/executions/e1/events", true)
	if err := <-cause; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("cause %v, want http.ErrServerClosed", err)
	}
}

// A path a native route serves with another method keeps the mux's 405; only
// an unrouted path reaches the frontend.
func TestFrontendLeavesMethodMismatch(t *testing.T) {
	h := New(Config{Identity: granting{}, Rest: tag("rest"), Stream: tag("stream"),
		Frontend: site, Mounts: []Mount{{Pattern: "POST /branches/{id}/messages", Handler: text("m")}}})
	if rec := serve(h, "GET", "/branches/b1/messages", true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET on a POST route = %d %q, want 405", rec.Code, rec.Body.String())
	}
	if rec := serve(h, "GET", "/branches/b1/other", true); rec.Code != 200 || rec.Body.String() != "<html>app</html>" {
		t.Fatalf("unrouted path = %d %q, want index.html", rec.Code, rec.Body.String())
	}
}
