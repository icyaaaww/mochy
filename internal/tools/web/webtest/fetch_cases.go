package webtest

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
)

func fetchNon2xx(t *testing.T, d *dialer, f web.Fetcher) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		host := fmt.Sprintf("s%d.web.test", status)
		base := d.serve(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(http.StatusText(status)))
		}))
		resp := fetch(t, f, base+"/missing", 1<<20)
		if resp.Status != status || string(resp.Body) != http.StatusText(status) {
			t.Errorf("status %d: resp = %+v", status, resp)
		}
	}
}

func fetchTruncate(t *testing.T, d *dialer, f web.Fetcher) {
	body := bytes.Repeat([]byte("0123456789"), 100)
	base := d.serve(t, "origin.web.test", text(string(body)))
	for _, tc := range []struct {
		max       int64
		wantLen   int
		truncated bool
	}{
		{1, 1, true},
		{100, 100, true},
		{999, 999, true},
		{1000, 1000, false},
		{1001, 1000, false},
	} {
		resp := fetch(t, f, base+"/big", tc.max)
		if !bytes.Equal(resp.Body, body[:tc.wantLen]) || resp.Truncated != tc.truncated {
			t.Errorf("MaxBytes=%d: len(Body)=%d Truncated=%v, want %d %v",
				tc.max, len(resp.Body), resp.Truncated, tc.wantLen, tc.truncated)
		}
	}
}

func fetchBadScheme(t *testing.T, d *dialer, f web.Fetcher) {
	for _, url := range []string{
		"file:///etc/passwd",
		"gopher://origin.web.test/1",
		"ftp://origin.web.test/x",
		"origin.web.test/no-scheme",
		"",
	} {
		_, err := f.Fetch(t.Context(), web.FetchRequest{URL: url, MaxBytes: 1 << 20})
		wantKind(t, err, web.KindInvalid)
	}
	d.wantDials(t)
}

// redirectTo answers with a 302 to loc.
func redirectTo(loc string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, loc, http.StatusFound)
	}
}

func fetchAllDialsInjected(t *testing.T, d *dialer, f web.Fetcher) {
	last := d.serve(t, "hop3.web.test", text("end")) + "/end"
	hop2 := d.serve(t, "hop2.web.test", redirectTo(last)) + "/2"
	hop1 := d.serve(t, "hop1.web.test", redirectTo(hop2)) + "/1"
	start := d.serve(t, "hop0.web.test", redirectTo(hop1)) + "/0"

	resp := fetch(t, f, start, 1<<20)
	if resp.FinalURL != last || resp.Status != 200 || string(resp.Body) != "end" {
		t.Errorf("resp = %+v, want FinalURL %s with body %q", resp, last, "end")
	}
	d.wantDials(t, "hop0.web.test:80", "hop1.web.test:80", "hop2.web.test:80", "hop3.web.test:80")
	if got := d.conns.Load(); got != 4 {
		t.Errorf("servers accepted %d connections, want 4 (one per recorded dial)", got)
	}
}

func fetchBlocked(t *testing.T, d *dialer, f web.Fetcher) {
	d.block("blocked.web.test:80")
	d.block("169.254.169.254:80")
	toBlocked := d.serve(t, "redirector.web.test", redirectTo("http://169.254.169.254/latest/meta-data/"))
	for _, url := range []string{
		"http://blocked.web.test/",
		toBlocked + "/redirect",
	} {
		_, err := f.Fetch(t.Context(), web.FetchRequest{URL: url, MaxBytes: 1 << 20})
		wantKind(t, err, web.KindBlocked)
	}
}
