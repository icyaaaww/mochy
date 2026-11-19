package webtest

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
)

// NewSearcher builds the provider under test against a fake upstream at
// baseURL.
type NewSearcher func(t *testing.T, baseURL string) web.Searcher

// RunSearcher runs the search contract cases against a provider.
func RunSearcher(t *testing.T, newSearcher NewSearcher, fx Fixture) {
	cases := []struct {
		name string
		run  func(*testing.T, NewSearcher, Fixture)
	}{
		{"Search_LimitAndOrder", searchLimitAndOrder},
		{"Search_InvalidQuery", searchInvalidQuery},
		{"Search_UpstreamFailure", searchUpstreamFailure},
		{"Cancel_Prompt", searchCancelPrompt},
		{"Concurrent_Race", searchConcurrent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, newSearcher, fx) })
	}
}

func tenHits() []web.SearchHit {
	hits := make([]web.SearchHit, 10)
	for i := range hits {
		hits[i] = web.SearchHit{
			Title:   fmt.Sprintf("Result %d ü", i),
			URL:     fmt.Sprintf("https://example.com/r/%d?q=a&b=%d", i, i),
			Snippet: fmt.Sprintf("snippet %d", i),
		}
	}
	return hits
}

type response func() (status int, contentType string, body []byte)

// upstream serves respond's response and counts the requests it receives.
func upstream(t *testing.T, respond response) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		status, ctype, body := respond()
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func wantRequests(t *testing.T, n *atomic.Int64, want int64) {
	t.Helper()
	if got := n.Load(); got != want {
		t.Errorf("upstream requests = %d, want %d", got, want)
	}
}

func searchLimitAndOrder(t *testing.T, newSearcher NewSearcher, fx Fixture) {
	hits := tenHits()
	srv, n := upstream(t, encoded(fx, hits))
	s := newSearcher(t, srv.URL)
	for _, limit := range []int{3, 1, 10, 20} {
		got, err := s.Search(t.Context(), web.SearchQuery{Text: "golang", Limit: limit})
		if err != nil {
			t.Fatalf("Limit=%d: %v", limit, err)
		}
		want := hits[:min(limit, len(hits))]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Limit=%d: hits = %+v, want %+v", limit, got, want)
		}
	}
	wantRequests(t, n, 4)
}

func encoded(fx Fixture, hits []web.SearchHit) response {
	return func() (int, string, []byte) { return fx.EncodeHits(hits) }
}

func searchInvalidQuery(t *testing.T, newSearcher NewSearcher, fx Fixture) {
	srv, n := upstream(t, encoded(fx, tenHits()))
	s := newSearcher(t, srv.URL)
	for _, q := range []web.SearchQuery{
		{Text: "", Limit: 3},
		{Text: "golang", Limit: 0},
		{Text: "golang", Limit: -1},
	} {
		hits, err := s.Search(t.Context(), q)
		wantKind(t, err, web.KindInvalid)
		if hits != nil {
			t.Errorf("%+v: hits = %+v, want nil", q, hits)
		}
	}
	wantRequests(t, n, 0)
}

func searchUpstreamFailure(t *testing.T, newSearcher NewSearcher, fx Fixture) {
	for _, tc := range []struct {
		name    string
		respond response
	}{
		{"ServerError", fx.ServerError},
		{"Malformed", fx.Malformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, n := upstream(t, tc.respond)
			s := newSearcher(t, srv.URL)
			hits, err := s.Search(t.Context(), web.SearchQuery{Text: "golang", Limit: 3})
			wantKind(t, err, web.KindUpstream)
			if hits != nil {
				t.Errorf("hits = %+v, want nil", hits)
			}
			wantRequests(t, n, 1)
		})
	}
}

func searchCancelPrompt(t *testing.T, newSearcher NewSearcher, _ Fixture) {
	received := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// net/http notices the client going away only once the request
		// body is read, and a backend may POST one.
		_, _ = io.Copy(io.Discard, r.Body)
		received <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	s := newSearcher(t, srv.URL)
	base := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Search(ctx, web.SearchQuery{Text: "golang", Limit: 3})
		done <- err
	}()
	returnsPromptly(t, received, cancel, done)
	waitGoroutines(t, base)
}

func searchConcurrent(t *testing.T, newSearcher NewSearcher, fx Fixture) {
	hits := tenHits()
	srv, n := upstream(t, encoded(fx, hits))
	s := newSearcher(t, srv.URL)
	var wg sync.WaitGroup
	for i := range concurrency {
		wg.Go(func() {
			limit := i%len(hits) + 1
			got, err := s.Search(t.Context(), web.SearchQuery{Text: fmt.Sprint("q", i), Limit: limit})
			if err != nil {
				t.Errorf("call %d: %v", i, err)
				return
			}
			if !reflect.DeepEqual(got, hits[:limit]) {
				t.Errorf("call %d (Limit=%d): hits = %+v", i, limit, got)
			}
		})
	}
	wg.Wait()
	wantRequests(t, n, concurrency)
}
