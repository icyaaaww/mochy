package blobtest

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

// signSlack absorbs the whole-second rounding of signature expiry.
const signSlack = time.Second

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) ok() bool { return r.status >= 200 && r.status < 300 }

// send issues the signed request to rawURL with body, copying sg.Headers.
// mutate, when non-nil, edits the request before it is sent.
func send(t *testing.T, s Subject, method, rawURL string, sg blob.Signed, body []byte, mutate func(*http.Request)) response {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for k, vs := range sg.Headers {
		req.Header[k] = append([]string(nil), vs...)
	}
	req.ContentLength = int64(len(body))
	if body == nil {
		req.Body = http.NoBody
	}
	if mutate != nil {
		mutate(req)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: b}
}

// tampered returns variants of rawURL that each alter one signed part: every
// query value in turn, and the path.
func tampered(t *testing.T, rawURL string) []string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("signed URL %q: %v", rawURL, err)
	}
	var out []string
	q := u.Query()
	for k := range q {
		v := *u
		vq := u.Query()
		vq.Set(k, vq.Get(k)+"x")
		v.RawQuery = vq.Encode()
		out = append(out, v.String())
	}
	p := *u
	p.Path += "x"
	p.RawPath = ""
	out = append(out, p.String())
	return out
}

// wantExpiry checks that ExpiresAt lies in (before, after+ttl].
func wantExpiry(t *testing.T, sg blob.Signed, before time.Time, ttl time.Duration) {
	t.Helper()
	latest := time.Now().Add(ttl)
	if sg.ExpiresAt.After(latest) || !sg.ExpiresAt.After(before) {
		t.Fatalf("ExpiresAt %v outside (%v, %v]", sg.ExpiresAt, before, latest)
	}
}

// waitPast sleeps until ExpiresAt plus the signing slack has passed.
func waitPast(sg blob.Signed) {
	time.Sleep(time.Until(sg.ExpiresAt.Add(signSlack)))
}
