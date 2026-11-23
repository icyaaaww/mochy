package hosted_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
)

// Cross-origin redirects are refused so custom API key headers are never
// forwarded to another host; same-origin redirects still work.
func TestClientRedirects(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
		case "/same":
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
		case "/final":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := hosted.Client(5 * time.Second)
	var out struct {
		OK bool `json:"ok"`
	}
	err := hosted.PostJSON(t.Context(), client, srv.URL+"/cross",
		map[string]string{"x-api-key": "secret", "X-Subscription-Token": "secret"},
		map[string]string{"q": "x"}, "test", hosted.MaxResponseBytes, &out)
	var we *web.Error
	if !errors.As(err, &we) || we.Kind != web.KindUnreachable || !strings.Contains(err.Error(), "cross-origin redirect") {
		t.Fatalf("cross-origin err = %v, want KindUnreachable cross-origin redirect", err)
	}
	if leaked.Load() != 0 {
		t.Fatalf("cross-origin target received %d request(s), want 0", leaked.Load())
	}

	if err := hosted.PostJSON(t.Context(), client, srv.URL+"/same",
		map[string]string{"x-api-key": "secret"}, map[string]string{"q": "x"}, "test", hosted.MaxResponseBytes, &out); err != nil || !out.OK {
		t.Fatalf("same-origin redirect: err=%v out=%+v", err, out)
	}
}

// FetchResponseLimit keeps room above a full-size page body for JSON
// wrapping and escaping, while Do still bounds oversized answers.
func TestFetchResponseLimit(t *testing.T) {
	const pageCap = 10 << 20
	if got := hosted.FetchResponseLimit(pageCap); got <= pageCap || got > hosted.MaxFetchResponseBytes {
		t.Fatalf("FetchResponseLimit(%d) = %d", pageCap, got)
	}
	if got := hosted.FetchResponseLimit(100 << 20); got != hosted.MaxFetchResponseBytes {
		t.Fatalf("capped FetchResponseLimit = %d, want %d", got, hosted.MaxFetchResponseBytes)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"` + strings.Repeat("a", 64) + `"}`))
	}))
	defer srv.Close()

	client := hosted.Client(5 * time.Second)
	var out struct {
		Text string `json:"text"`
	}
	err := hosted.PostJSON(t.Context(), client, srv.URL, nil, map[string]string{}, "test", 32, &out)
	var we *web.Error
	if !errors.As(err, &we) || we.Kind != web.KindUpstream || !strings.Contains(err.Error(), "decode response") {
		t.Fatalf("oversized err = %v, want KindUpstream decode response", err)
	}
}
