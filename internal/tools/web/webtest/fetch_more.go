package webtest

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
)

// fetchUnreachable: a dial that fails without a Blocked() error is
// KindUnreachable, not KindBlocked.
func fetchUnreachable(t *testing.T, d *dialer, f web.Fetcher) {
	_, err := f.Fetch(t.Context(), web.FetchRequest{URL: "http://nowhere.web.test/", MaxBytes: 1 << 20})
	wantKind(t, err, web.KindUnreachable)
}

func fetchRedirectCap(t *testing.T, d *dialer, f web.Fetcher) {
	var n atomic.Int64
	base := d.serve(t, "loop.web.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, fmt.Sprintf("/r/%d", n.Add(1)), http.StatusFound)
	}))
	_, err := f.Fetch(t.Context(), web.FetchRequest{URL: base + "/r/0", MaxBytes: 1 << 20})
	wantKind(t, err, web.KindUpstream)
	if got := n.Load(); got < 4 {
		t.Errorf("followed %d requests before giving up, want >= 4 (3 redirects)", got)
	}
}

func fetchCancelPrompt(t *testing.T, d *dialer, f web.Fetcher) {
	received := make(chan struct{}, 1)
	base := d.serve(t, "hang.web.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		<-r.Context().Done()
	}))
	base0 := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := f.Fetch(ctx, web.FetchRequest{URL: base + "/hang", MaxBytes: 1 << 20})
		done <- err
	}()
	returnsPromptly(t, received, cancel, done)
	waitGoroutines(t, base0)
}

func fetchConcurrent(t *testing.T, d *dialer, f web.Fetcher) {
	base := d.serve(t, "origin.web.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(r.URL.Path))
	}))
	var wg sync.WaitGroup
	for i := range concurrency {
		wg.Go(func() {
			path := fmt.Sprintf("/item/%d", i)
			resp, err := f.Fetch(t.Context(), web.FetchRequest{URL: base + path, MaxBytes: 1 << 20})
			if err != nil {
				t.Errorf("call %d: %v", i, err)
				return
			}
			if string(resp.Body) != path || resp.FinalURL != base+path {
				t.Errorf("call %d: FinalURL %s body %q, want path %s", i, resp.FinalURL, resp.Body, path)
			}
		})
	}
	wg.Wait()
}
