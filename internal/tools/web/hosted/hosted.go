// Package hosted is what every hosted web provider (tools/web/<name>)
// shares: one connection pool, one way to send a request and read its JSON
// answer into the port's error kinds, and the check and shaping of a
// fetched page. A provider keeps only its own request and answer shapes
// and where its key goes.
package hosted

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
)

// MaxResponseBytes bounds a search answer read; a longer one does not decode.
const MaxResponseBytes = 10 << 20

// MaxFetchResponseBytes caps a hosted fetch JSON envelope above a page's
// MaxBytes so a full-size page (with JSON wrapper, escaping or multi-byte
// characters) still decodes and is cut by Extracted.
const MaxFetchResponseBytes = 48 << 20

// FetchResponseLimit is the HTTP response read bound for a hosted fetch
// asking for up to maxBytes of page body.
func FetchResponseLimit(maxBytes int64) int64 {
	if maxBytes <= 0 {
		return MaxResponseBytes
	}
	const envelope = 1 << 20
	if maxBytes > (MaxFetchResponseBytes-envelope)/4 {
		return MaxFetchResponseBytes
	}
	return max(MaxResponseBytes, 4*maxBytes+envelope)
}

const idleTimeout = 90 * time.Second

// transport is shared by every provider: a user's provider is built per
// call with their key, and one pool lets those calls reuse connections
// instead of leaving a pool of idle ones behind each. It reaches the
// provider's own endpoint through the proxy environment, like any other
// configured upstream, not through the WebFetch dial guard.
var transport = &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, IdleConnTimeout: idleTimeout}

// Client is a client on the shared pool whose requests end after timeout.
// Cross-origin redirects are refused so custom API key headers are never
// forwarded to another host.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: sameOriginRedirect}
}

func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if !sameOrigin(via[0].URL, req.URL) {
		return fmt.Errorf("cross-origin redirect to %s refused", req.URL.Host)
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch {
	case strings.EqualFold(u.Scheme, "https"):
		return "443"
	case strings.EqualFold(u.Scheme, "http"):
		return "80"
	}
	return ""
}

// StatusError is an answer that was not 200: the provider, its status and
// its body, trimmed.
type StatusError struct {
	Provider string
	Code     int
	Body     string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d: %s", e.Provider, e.Code, e.Body)
}

// Do sends req and decodes a 200 answer's JSON into out, naming provider
// in errors, reading at most limit bytes (MaxResponseBytes when <= 0). A
// send that fails is KindUnreachable; a read that fails, another status (a
// StatusError) or a body that exceeds limit or does not decode is
// KindUpstream. Once ctx is done the bare context error is returned.
func Do(ctx context.Context, c *http.Client, req *http.Request, provider string, limit int64, out any) error {
	if limit <= 0 {
		limit = MaxResponseBytes
	}
	res, err := c.Do(req)
	if err != nil {
		return Failed(ctx, web.KindUnreachable, fmt.Errorf("%s request: %w", provider, err))
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return Failed(ctx, web.KindUpstream, fmt.Errorf("read response: %w", err))
	}
	if res.StatusCode != http.StatusOK {
		if int64(len(data)) > limit {
			data = data[:limit]
		}
		return &web.Error{Kind: web.KindUpstream,
			Err: &StatusError{Provider: provider, Code: res.StatusCode, Body: strings.TrimSpace(string(data))}}
	}
	if int64(len(data)) > limit {
		return &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("decode response: response exceeds %d bytes", limit)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("decode response: %w", err)}
	}
	return nil
}

// PostJSON posts body as JSON to url with the headers in header, then Do.
func PostJSON(ctx context.Context, c *http.Client, url string, header map[string]string, body any, provider string, limit int64, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	return Do(ctx, c, req, provider, limit, out)
}

// Failed is err as kind, or the bare context error once ctx is done.
func Failed(ctx context.Context, kind web.ErrorKind, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &web.Error{Kind: kind, Err: err}
}

// AdmitsURL reports whether rawURL's host passes q's domain filters.
func AdmitsURL(q web.SearchQuery, rawURL string) bool {
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = u.Hostname()
	}
	return q.Admits(host)
}

// CheckFetch is the check a hosted provider's Fetch makes before it sends
// anything: an http or https URL and a positive MaxBytes, else
// KindInvalid.
func CheckFetch(r web.FetchRequest) error {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || r.MaxBytes <= 0 {
		return &web.Error{Kind: web.KindInvalid, Err: fmt.Errorf("an http or https URL and a positive MaxBytes are required, got %q and %d", r.URL, r.MaxBytes)}
	}
	return nil
}

// Extracted is a hosted provider's extracted page as markdown: the
// request's URL when the provider reports no final one, 200 when it
// reports no status, and the body cut to r.MaxBytes and marked when
// longer.
func Extracted(r web.FetchRequest, finalURL string, status int, body, title, favicon string) web.FetchResponse {
	out := web.FetchResponse{FinalURL: finalURL, Status: status, ContentType: "text/markdown", Body: []byte(body),
		Title: title, Favicon: favicon}
	if out.FinalURL == "" {
		out.FinalURL = r.URL
	}
	if out.Status == 0 {
		out.Status = http.StatusOK
	}
	if int64(len(out.Body)) > r.MaxBytes {
		out.Body, out.Truncated = out.Body[:r.MaxBytes], true
	}
	return out
}
