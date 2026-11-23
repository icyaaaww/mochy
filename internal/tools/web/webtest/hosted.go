package webtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
)

// NewHostedFetcher builds the hosted fetch provider under test against a fake
// upstream at baseURL.
type NewHostedFetcher func(t *testing.T, baseURL string) web.Fetcher

// FetchFixture encodes answers to one fetch in a hosted provider's wire
// format: its only difference from the others.
type FetchFixture interface {
	// Page is a successful answer for a page at finalURL ("" for one the
	// provider reports no URL of) with title and markdown body; a provider
	// that reports no title leaves it out.
	Page(finalURL, title, body string) (status int, contentType string, payload []byte)
}

// RunHostedFetcher runs the cases every hosted fetch provider meets: what
// it reports of a page, the request's URL and 200 when it reports neither,
// a body cut at MaxBytes, nothing sent for an invalid request, a failed or
// malformed answer as KindUpstream, and a prompt return on cancel. Each
// provider tests its own request shape and how it reports a page it could
// not read.
func RunHostedFetcher(t *testing.T, newFetcher NewHostedFetcher, fx FetchFixture) {
	cases := []struct {
		name string
		run  func(*testing.T, NewHostedFetcher, FetchFixture)
	}{
		{"Fetch_Page", hostedPage},
		{"Fetch_Truncate", hostedTruncate},
		{"Fetch_FullSizeBody", hostedFullSizeBody},
		{"Fetch_InvalidSendsNothing", hostedInvalid},
		{"Fetch_UpstreamFailure", hostedUpstreamFailure},
		{"Cancel_Prompt", hostedCancel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, newFetcher, fx) })
	}
}

func page(fx FetchFixture, finalURL, title, body string) response {
	return func() (int, string, []byte) { return fx.Page(finalURL, title, body) }
}

func hostedPage(t *testing.T, newFetcher NewHostedFetcher, fx FetchFixture) {
	const reqURL, finalURL = "https://example.com/", "https://example.com/final"
	_, _, sample := fx.Page(finalURL, "Example", "# Example\n\nText.")
	wantURL := finalURL
	if !bytes.Contains(sample, []byte(finalURL)) {
		wantURL = reqURL
	}
	srv, n := upstream(t, page(fx, finalURL, "Example", "# Example\n\nText."))
	got, err := newFetcher(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: reqURL, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	wantRequests(t, n, 1)
	if got.FinalURL != wantURL ||
		got.Status != http.StatusOK || got.ContentType != "text/markdown" ||
		string(got.Body) != "# Example\n\nText." || got.Truncated || got.Title != "" && got.Title != "Example" {
		t.Fatalf("response %+v, want FinalURL %q", got, wantURL)
	}
	srv, _ = upstream(t, page(fx, "", "", "text"))
	got, err = newFetcher(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/a?q", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalURL != "https://e.x/a?q" || got.Status != http.StatusOK {
		t.Fatalf("without a reported URL or status: %+v", got)
	}
}

func hostedTruncate(t *testing.T, newFetcher NewHostedFetcher, fx FetchFixture) {
	srv, _ := upstream(t, page(fx, "https://e.x/", "", "long"))
	got, err := newFetcher(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/", MaxBytes: 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Body) != "lo" || !got.Truncated {
		t.Fatalf("body %q truncated %v", got.Body, got.Truncated)
	}
}

// A page whose body hits the 10 MiB WebFetch limit still decodes inside
// its JSON envelope and is cut cleanly when one byte longer.
func hostedFullSizeBody(t *testing.T, newFetcher NewHostedFetcher, fx FetchFixture) {
	const limit = 10 << 20
	srv, _ := upstream(t, page(fx, "https://e.x/big", "Big", strings.Repeat("a", limit+1)))
	got, err := newFetcher(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/big", MaxBytes: limit})
	if err != nil {
		t.Fatalf("10 MiB hosted fetch failed: %v", err)
	}
	if int64(len(got.Body)) != limit || !got.Truncated {
		t.Fatalf("len=%d truncated=%v, want %d true", len(got.Body), got.Truncated, limit)
	}
}

func hostedInvalid(t *testing.T, newFetcher NewHostedFetcher, fx FetchFixture) {
	srv, n := upstream(t, page(fx, "", "", "x"))
	f := newFetcher(t, srv.URL)
	for _, r := range []web.FetchRequest{{URL: "ftp://e.x/", MaxBytes: 1}, {URL: "https://e.x/", MaxBytes: 0}, {URL: "::", MaxBytes: 1}} {
		_, err := f.Fetch(t.Context(), r)
		wantKind(t, err, web.KindInvalid)
	}
	wantRequests(t, n, 0)
}

func hostedUpstreamFailure(t *testing.T, newFetcher NewHostedFetcher, _ FetchFixture) {
	for _, r := range []response{
		func() (int, string, []byte) { return http.StatusInternalServerError, "text/plain", []byte("boom") },
		func() (int, string, []byte) { return http.StatusOK, "application/json", []byte(`{"data":`) },
	} {
		srv, n := upstream(t, r)
		_, err := newFetcher(t, srv.URL).Fetch(t.Context(), web.FetchRequest{URL: "https://e.x/", MaxBytes: 1 << 20})
		wantKind(t, err, web.KindUpstream)
		wantRequests(t, n, 1)
	}
}

func hostedCancel(t *testing.T, newFetcher NewHostedFetcher, _ FetchFixture) {
	received := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The server sees the client hang up only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body) // only arrival matters
		received <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := newFetcher(t, srv.URL).Fetch(ctx, web.FetchRequest{URL: "https://e.x/", MaxBytes: 1})
		done <- err
	}()
	<-received
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want context.Canceled", err)
		}
	case <-time.After(cancelBudget + settle):
		t.Fatal("no return after cancel")
	}
}
