package proxy

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// instance is a fake new-server instance whose /readyz answers ready.
type instance struct {
	srv   *httptest.Server
	ready atomic.Bool
	seen  chan *http.Request
}

func newInstance(t *testing.T, h http.HandlerFunc) *instance {
	t.Helper()
	in := &instance{seen: make(chan *http.Request, 64)}
	in.ready.Store(true)
	in.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			if !in.ready.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		in.seen <- r
		if h != nil {
			h(w, r)
		}
	}))
	t.Cleanup(in.srv.Close)
	return in
}

func start(t *testing.T, ins ...*instance) *Proxy {
	t.Helper()
	var names, urls []string
	for i, in := range ins {
		names = append(names, string(rune('a'+i)))
		urls = append(urls, in.srv.URL)
	}
	p, err := Start("127.0.0.1:0", names, urls, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func get(t *testing.T, u string) *http.Response {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestRoundRobin(t *testing.T) {
	p := start(t, newInstance(t, nil), newInstance(t, nil))
	var got []string
	for range 4 {
		got = append(got, get(t, p.URL()+"/api/x").Header.Get(Header))
	}
	for i := 1; i < len(got); i++ {
		if got[i] == got[i-1] {
			t.Fatalf("consecutive requests on one instance: %v", got)
		}
	}
	if h := p.Hits(); h["a"] != 2 || h["b"] != 2 {
		t.Errorf("hits = %v, want 2 each", h)
	}
}

func TestHostKeptNoForwardedHeaders(t *testing.T) {
	in := newInstance(t, nil)
	p := start(t, in)
	get(t, p.URL()+"/api/x")
	r := <-in.seen
	if r.Host != p.ln.Addr().String() {
		t.Errorf("Host = %q, want the proxy's %q", r.Host, p.ln.Addr())
	}
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
		if v := r.Header.Get(h); v != "" {
			t.Errorf("%s = %q, want none", h, v)
		}
	}
}

func TestStreamFlushedAtOnce(t *testing.T) {
	release := make(chan struct{})
	in := newInstance(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: one\n\n"))
		w.(http.Flusher).Flush()
		<-release
	})
	defer close(release)
	p := start(t, in)
	resp, err := http.Get(p.URL() + "/api/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(resp.Body).ReadString('\n')
		line <- s
	}()
	select {
	case s := <-line:
		if s != "data: one\n" {
			t.Fatalf("first line %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first event not flushed while the stream stays open")
	}
}

func TestSkipsInstanceNotReady(t *testing.T) {
	a, b := newInstance(t, nil), newInstance(t, nil)
	p := start(t, a, b)
	b.ready.Store(false) // draining: /readyz 503
	p.probeAll(context.Background())
	for range 4 {
		if got := get(t, p.URL()+"/api/x").Header.Get(Header); got != "a" {
			t.Fatalf("request went to %q while b drains", got)
		}
	}
	b.ready.Store(true)
	p.probeAll(context.Background())
	seen := map[string]bool{}
	for range 4 {
		seen[get(t, p.URL()+"/api/x").Header.Get(Header)] = true
	}
	if !seen["b"] {
		t.Error("b never served again after it was ready")
	}
}

func TestDeadInstance(t *testing.T) {
	a, b := newInstance(t, nil), newInstance(t, nil)
	p := start(t, a, b)
	b.srv.Close() // a crash: dials are refused
	for i := range 6 {
		if code := get(t, p.URL()+"/api/x").StatusCode; code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200: a refused dial moves a request without a body to the next instance", i, code)
		}
	}
}

// A refused dial sent nothing, so a request without a body goes to the
// next instance; one with a body is not replayed and answers 502. The probe
// is stopped and the ready flags set by hand, so which instance is tried
// first is fixed by the round robin alone.
func TestRefusedDialRetriedOnlyWithoutBody(t *testing.T) {
	a, b := newInstance(t, nil), newInstance(t, nil)
	p := start(t, a, b)
	p.stop()
	p.wg.Wait()
	b.srv.Close()
	for range 2 {
		p.backends[1].ready.Store(true) // the probe stopped seeing the crash
		resp := get(t, p.URL()+"/api/x")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(Header) != "a" {
			t.Fatalf("GET: status %d from %q, want 200 from a", resp.StatusCode, resp.Header.Get(Header))
		}
	}
	if hits := p.Hits(); hits["b"] != 2 || hits["a"] != 2 {
		t.Fatalf("hits %v: want each GET to dial b first (refused) and be served by a", hits)
	}
	for len(a.seen) > 0 {
		<-a.seen
	}
	p.backends[0].ready.Store(false)
	p.backends[1].ready.Store(true)
	resp, err := http.Post(p.URL()+"/api/x", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("POST with a body: status %d, want 502", resp.StatusCode)
	}
	if len(a.seen) != 0 {
		t.Error("the POST was replayed on a")
	}
}

func TestNoInstanceReady(t *testing.T) {
	a := newInstance(t, nil)
	a.ready.Store(false)
	p := start(t, a)
	if got := get(t, p.URL()+"/").StatusCode; got != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", got)
	}
}

func TestStartArgs(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		urls  []string
	}{
		{"none", nil, nil},
		{"mismatched", []string{"a"}, []string{"http://x", "http://y"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if p, err := Start("127.0.0.1:0", tc.names, tc.urls, nil); err == nil {
				p.Close()
				t.Fatal("Start accepted bad arguments")
			}
		})
	}
}

// lines is an access log the test can read while the proxy writes it.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(b)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestAccessLog(t *testing.T) {
	log := &lines{}
	in := newInstance(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	p, err := Start("127.0.0.1:0", []string{"a"}, []string{in.srv.URL}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	get(t, p.URL()+"/api/x?q=1")
	// The line is written once the handler returns, after the client
	// already has the response.
	deadline := time.Now().Add(2 * time.Second)
	for strings.Count(log.String(), "\n") < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	ts := `\d\d:\d\d:\d\d\.\d{3}`
	re := regexp.MustCompile(`^` + ts + ` a GET /api/x\?q=1 >\n` + ts + ` a GET /api/x\?q=1 418 \d+ms\n$`)
	if !re.MatchString(log.String()) {
		t.Errorf("access log %q", log.String())
	}
}

// Ready names the instances the proxy routes to: one whose /readyz says no
// at start is out, and one whose dial is refused is out from that request
// on, with no clock involved.
func TestReady(t *testing.T) {
	a, b := newInstance(t, nil), newInstance(t, nil)
	b.ready.Store(false)
	p := start(t, a, b)
	if got := p.Ready(); !got["a"] || got["b"] {
		t.Fatalf("ready %v, want a only", got)
	}
	c := newInstance(t, nil)
	q := start(t, a, c)
	if got := q.Ready(); !got["a"] || !got["b"] {
		t.Fatalf("ready %v, want both", got)
	}
	c.srv.Close()
	for range 2 { // round robin: one of two requests dials the dead instance
		get(t, q.URL()+"/api/x")
	}
	if got := q.Ready(); !got["a"] || got["b"] {
		t.Fatalf("ready %v after a refused dial, want a only", got)
	}
}
