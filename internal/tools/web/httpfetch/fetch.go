// Package httpfetch is the net/http provider of web.Fetcher. Its only way to
// the network is the injected web.DialFunc: Transport.Proxy is nil, so the
// proxy environment is never read, and every redirect hop dials through it.
package httpfetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
)

var (
	ErrNoDial            = errors.New("httpfetch: Config.Dial is required")
	ErrNegativeRedirects = errors.New("httpfetch: Config.MaxRedirects must not be negative")

	errTooManyRedirects = errors.New("too many redirects")
)

type Config struct {
	Dial         web.DialFunc
	MaxRedirects int    // redirects followed per Fetch; 0 follows none
	UserAgent    string // empty sends Go's default User-Agent
	// Timeout bounds a whole Fetch: dial, redirects and reading the body.
	// Zero leaves it to the caller's context.
	Timeout time.Duration
}

// Fetcher is safe for concurrent use. Idle connections are pooled across
// calls and closed after idleTimeout.
type Fetcher struct {
	client    *http.Client
	userAgent string
}

const idleTimeout = 90 * time.Second

func New(cfg Config) (*Fetcher, error) {
	if cfg.Dial == nil {
		return nil, ErrNoDial
	}
	if cfg.MaxRedirects < 0 {
		return nil, ErrNegativeRedirects
	}
	tr := &http.Transport{
		Proxy:             nil,
		DialContext:       cfg.Dial,
		ForceAttemptHTTP2: true,
		IdleConnTimeout:   idleTimeout,
	}
	max := cfg.MaxRedirects
	client := &http.Client{
		Transport: tr,
		Timeout:   cfg.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > max {
				return fmt.Errorf("%w (limit %d)", errTooManyRedirects, max)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to unsupported scheme %q", req.URL.Scheme)
			}
			// net/http would turn userinfo in a Location into basic auth.
			req.URL.User = nil
			return nil
		},
	}
	return &Fetcher{client: client, userAgent: cfg.UserAgent}, nil
}

var _ web.Fetcher = (*Fetcher)(nil)

func (f *Fetcher) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	u, err := checkURL(r.URL)
	if err != nil {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid, Err: err}
	}
	if r.MaxBytes <= 0 {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid,
			Err: fmt.Errorf("MaxBytes must be positive, got %d", r.MaxBytes)}
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) { connected.Store(false) },
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid, Err: err}
	}
	if f.userAgent != "" {
		req.Header.Set("User-Agent", f.userAgent)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return web.FetchResponse{}, classify(ctx, err, connected.Load())
	}
	defer resp.Body.Close()
	body, truncated, err := readCapped(resp.Body, r.MaxBytes)
	if err != nil {
		return web.FetchResponse{}, classify(ctx, err, true)
	}
	return web.FetchResponse{
		FinalURL:    resp.Request.URL.String(),
		Status:      resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        body,
		Truncated:   truncated,
	}, nil
}

// checkURL accepts absolute http and https URLs with a host and without
// userinfo, since a Fetch never sends credentials.
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, err
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, fmt.Errorf("unsupported URL scheme %q in %q", u.Scheme, raw)
	case u.Host == "":
		return nil, fmt.Errorf("URL %q has no host", raw)
	case u.User != nil:
		return nil, fmt.Errorf("URL %q carries credentials", u.Redacted())
	}
	return u, nil
}

// readCapped reads at most max bytes and reports whether more followed.
func readCapped(r io.Reader, max int64) ([]byte, bool, error) {
	limit := max
	if limit < math.MaxInt64 {
		limit++
	}
	body, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return nil, false, err
	}
	if int64(len(body)) > max {
		return body[:max], true, nil
	}
	return body, false, nil
}
