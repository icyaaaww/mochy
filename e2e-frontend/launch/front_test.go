package launch

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// api answers /api/echo with the path and host it got, and /api/stream
// with one line, then a second after release.
func api(t *testing.T, release chan struct{}) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/echo", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.URL.RequestURI()+" "+r.Host)
	})
	mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "second\n")
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func dist(t *testing.T) string {
	dir := t.TempDir()
	for name, body := range map[string]string{"index.html": "INDEX", "assets/app.js": "JS", "sw.js": "SW"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func get(t *testing.T, u string) (int, string) {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestFrontServesTheFrontendAndProxiesAPI(t *testing.T) {
	f, err := StartFront(dist(t), api(t, nil).URL)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	host := f.URL()[len("http://"):]
	tests := []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, "INDEX"},
		{"/index.html", 200, "INDEX"}, // no redirect to ./
		{"/assets/app.js", 200, "JS"},
		{"/sw.js", 200, "SW"},
		{"/chat/c/abc", 200, "INDEX"}, // SPA fallback
		{"/assets", 200, "INDEX"},     // a directory is not served
		{"/api/echo?x=1", 200, "/api/echo?x=1 " + host},
		{"/api/missing", 404, "404 page not found\n"},
	}
	for _, tc := range tests {
		status, body := get(t, f.URL()+tc.path)
		if status != tc.status || body != tc.body {
			t.Errorf("GET %s = %d %q, want %d %q", tc.path, status, body, tc.status, tc.body)
		}
	}
}

// A stream reaches the browser as the server flushes it, not at its end.
func TestFrontFlushesStreams(t *testing.T) {
	release := make(chan struct{})
	f, err := StartFront(dist(t), api(t, release).URL)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	resp, err := http.Get(f.URL() + "/api/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	select {
	case l := <-lines:
		if l != "first" {
			t.Fatalf("first line %q", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first line not delivered before the stream ended")
	}
	close(release)
	if l := <-lines; l != "second" {
		t.Fatalf("second line %q", l)
	}
}

// Without a build every page is 404, as for the new server without --frontend-dir, and
// /api still works.
func TestFrontWithoutFrontend(t *testing.T) {
	f, err := StartFront("", api(t, nil).URL)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if status, _ := get(t, f.URL()+"/"); status != 404 {
		t.Errorf("GET / = %d, want 404", status)
	}
	if status, _ := get(t, f.URL()+"/api/echo"); status != 200 {
		t.Errorf("GET /api/echo = %d, want 200", status)
	}
}
