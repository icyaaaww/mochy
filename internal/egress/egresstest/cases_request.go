package egresstest

import (
	"io"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
)

// recorder keeps the raw requests an upstream received.
type recorder struct {
	mu   sync.Mutex
	dump []string
	hdr  []http.Header
}

func (rec *recorder) handler(w http.ResponseWriter, r *http.Request) {
	d, _ := httputil.DumpRequest(r, true)
	rec.mu.Lock()
	rec.dump = append(rec.dump, string(d))
	rec.hdr = append(rec.hdr, r.Header.Clone())
	rec.mu.Unlock()
	io.WriteString(w, "ok")
}

func (rec *recorder) only(t *testing.T) (string, http.Header) {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.dump) != 1 {
		t.Fatalf("upstream got %d requests, want 1", len(rec.dump))
	}
	return rec.dump[0], rec.hdr[0]
}

func sendOK(t *testing.T, s egress.Sender, tg egress.Target, r egress.Request) {
	t.Helper()
	resp, err := send(t, t.Context(), s, tg, r)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if _, err := readAll(resp); err != nil {
		t.Fatalf("Body: %v", err)
	}
}

var credentialHeaders = []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Api-Key"}

func authApplied(t *testing.T, p Provider) {
	rec := &recorder{}
	u := newUpstream(t, rec.handler)
	s, tg := p.New(t)
	r := request(u.URL)
	r.Auth = egress.Auth{Header: "x-api-key", Prefix: "Key ", Value: kernel.NewSecret("sk-egresstest")}
	sendOK(t, s, tg, r)
	if _, h := rec.only(t); h.Get("X-Api-Key") != "Key sk-egresstest" || len(h.Values("X-Api-Key")) != 1 {
		t.Fatalf("upstream X-Api-Key = %q", h.Values("X-Api-Key"))
	}

	rec = &recorder{}
	u = newUpstream(t, rec.handler)
	sendOK(t, s, tg, request(u.URL))
	_, h := rec.only(t)
	for _, k := range credentialHeaders {
		if v := h.Values(k); len(v) > 0 {
			t.Fatalf("zero Auth sent %s: %q", k, v)
		}
	}
}

func authConflictBlocked(t *testing.T, p Provider) {
	u := newUpstream(t, chunkedHandler)
	s, tg := p.New(t)
	r := request(u.URL)
	r.Auth = egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk-egresstest")}
	r.Header.Set("authorization", "Bearer other")
	_, err := send(t, t.Context(), s, tg, r)
	wantError(t, err, egress.KindBlocked, false, egress.ReasonForbiddenHeader)
	if n := u.hits.Load(); n != 0 {
		t.Fatalf("upstream hits = %d, want 0", n)
	}
}

func forbiddenHeaderRejected(t *testing.T, p Provider) {
	for _, h := range [][2]string{{"Cookie", "a=b"}, {"Host", "evil.example"}} {
		u := newUpstream(t, chunkedHandler)
		s, tg := p.New(t)
		r := request(u.URL)
		r.Header.Set(h[0], h[1])
		_, err := send(t, t.Context(), s, tg, r)
		wantError(t, err, egress.KindBlocked, false, egress.ReasonForbiddenHeader)
		if n := u.accepts.Load(); n != 0 {
			t.Fatalf("%s: upstream accepts = %d, want 0", h[0], n)
		}
	}
}

func attemptNotSentUpstream(t *testing.T, p Provider) {
	rec := &recorder{}
	u := newUpstream(t, rec.handler)
	s, tg := p.New(t)
	r := request(u.URL)
	r.Attempt = egress.Attempt{
		Tree: "egt-tree-marker", Branch: "egt-branch-marker", Run: "egt-run-marker", Admit: "egt-admit-marker",
		CatalogModelID: "egt-catalog-marker", ChannelID: "egt-channel-marker", Format: "egt-format-marker",
	}
	sendOK(t, s, tg, r)
	dump, _ := rec.only(t)
	for _, m := range []string{"egt-tree", "egt-branch", "egt-run", "egt-admit", "egt-catalog", "egt-channel", "egt-format", string(r.ID)} {
		if strings.Contains(dump, m) {
			t.Fatalf("upstream request contains %q:\n%s", m, dump)
		}
	}
}

func noRedirectFollow(t *testing.T, p Provider) {
	other := newUpstream(t, chunkedHandler)
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/stolen", http.StatusFound)
	})
	s, tg := p.New(t)
	r := request(u.URL)
	r.Auth = egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk-egresstest")}
	resp, err := send(t, t.Context(), s, tg, r)
	if p.NotApplicable.Has(t, "RawRedirect", p.Caps.RawRedirect) {
		if err != nil || resp.Status != http.StatusFound || !strings.HasSuffix(resp.Header.Get("Location"), "/stolen") {
			t.Fatalf("want raw 302, got resp=%v err=%v", resp, err)
		}
		readAll(resp)
	} else {
		wantError(t, err, egress.KindRedirected, true, "")
	}
	if n := other.accepts.Load(); n != 0 {
		t.Fatalf("redirect target accepts = %d, want 0", n)
	}
}
