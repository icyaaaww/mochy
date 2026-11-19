// Package firecrawl is the Firecrawl v2 provider of web.Searcher and
// web.Fetcher, as the old backend served both (internal/tools/
// firecrawl.go). Search posts <base>/search and maps the web results to
// hits; Fetch posts <base>/scrape for the page's main content as markdown,
// with its title, status, source URL and favicon. Validation of the
// model's input and result formatting belong to tools. Firecrawl reaches
// the page, so the only connection here is to the operator's endpoint,
// made like any other configured upstream: through the proxy environment,
// not the WebFetch dial guard.
package firecrawl

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
)

const (
	// DefaultBaseURL is the API used when Config.BaseURL is empty.
	DefaultBaseURL = "https://api.firecrawl.dev/v2"
	// httpTimeout is longer than Firecrawl's own 60s scrape timeout.
	httpTimeout = 70 * time.Second
	// maxResponseBytes caps the response read (the old 10MB).
	maxResponseBytes = 10 << 20
	idleTimeout      = 90 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("firecrawl: an API key is required")

type Config struct {
	APIKey  kernel.Secret
	BaseURL string // empty is DefaultBaseURL
}

// Backend is safe for concurrent use.
type Backend struct {
	key    kernel.Secret
	base   string
	client *http.Client
}

var (
	_ web.Searcher = (*Backend)(nil)
	_ web.Fetcher  = (*Backend)(nil)
)

func New(cfg Config) (*Backend, error) {
	if cfg.APIKey.Reveal() == "" {
		return nil, ErrNoAPIKey
	}
	base := cfg.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, IdleConnTimeout: idleTimeout}
	return &Backend{key: cfg.APIKey, base: strings.TrimRight(base, "/"),
		client: &http.Client{Transport: tr, Timeout: httpTimeout}}, nil
}

type searchRequest struct {
	Query          string   `json:"query"`
	Limit          int      `json:"limit,omitempty"`
	IncludeDomains []string `json:"includeDomains,omitempty"`
	ExcludeDomains []string `json:"excludeDomains,omitempty"`
}

type searchResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
	Data    struct {
		Web []struct {
			URL         string `json:"url"`
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"web"`
	} `json:"data"`
}

func (s *Backend) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	if q.Text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty query or non-positive limit")}
	}
	var resp searchResponse
	err := s.post(ctx, "/search", searchRequest{Query: q.Text, Limit: q.Limit,
		IncludeDomains: q.AllowedDomains, ExcludeDomains: q.BlockedDomains}, &resp)
	if err != nil {
		return nil, err
	}
	if !resp.Success {
		return nil, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("firecrawl search failed: %s", orUnknown(resp.Error))}
	}
	hits := make([]web.SearchHit, 0, min(q.Limit, len(resp.Data.Web)))
	for _, w := range resp.Data.Web[:min(q.Limit, len(resp.Data.Web))] {
		hits = append(hits, web.SearchHit{Title: w.Title, URL: w.URL, Snippet: w.Description})
	}
	return hits, nil
}

type scrapeRequest struct {
	URL             string              `json:"url"`
	Formats         []map[string]string `json:"formats"`
	OnlyMainContent bool                `json:"onlyMainContent"`
}

type scrapeResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
	Data    struct {
		Markdown string `json:"markdown"`
		Metadata struct {
			Title      string `json:"title"`
			SourceURL  string `json:"sourceURL"`
			StatusCode int    `json:"statusCode"`
			Favicon    string `json:"favicon"`
			Error      string `json:"error"`
		} `json:"metadata"`
	} `json:"data"`
}

// Fetch scrapes r.URL's main content as markdown. A page error Firecrawl
// reports is KindUpstream; the page's status is Status, 200 when it
// reports none.
func (s *Backend) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || r.MaxBytes <= 0 {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid,
			Err: fmt.Errorf("an http or https URL and a positive MaxBytes are required, got %q and %d", r.URL, r.MaxBytes)}
	}
	var resp scrapeResponse
	err = s.post(ctx, "/scrape", scrapeRequest{URL: r.URL, Formats: []map[string]string{{"type": "markdown"}}, OnlyMainContent: true}, &resp)
	if err != nil {
		return web.FetchResponse{}, err
	}
	m := resp.Data.Metadata
	switch {
	case !resp.Success:
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("firecrawl scrape failed: %s", orUnknown(resp.Error))}
	case m.Error != "":
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("firecrawl scrape error for %s: %s", r.URL, m.Error)}
	}
	out := web.FetchResponse{FinalURL: cmp.Or(m.SourceURL, r.URL), Status: cmp.Or(m.StatusCode, http.StatusOK),
		ContentType: "text/markdown", Body: []byte(resp.Data.Markdown), Title: m.Title, Favicon: m.Favicon}
	if int64(len(out.Body)) > r.MaxBytes {
		out.Body, out.Truncated = out.Body[:r.MaxBytes], true
	}
	return out, nil
}

func orUnknown(msg string) string { return cmp.Or(msg, "unknown error") }

// post sends body as JSON to path and decodes the answer into out.
func (s *Backend) post(ctx context.Context, path string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, bytes.NewReader(payload))
	if err != nil {
		return &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.key.Reveal())
	res, err := s.client.Do(req)
	if err != nil {
		return failed(ctx, web.KindUnreachable, fmt.Errorf("firecrawl request: %w", err))
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return failed(ctx, web.KindUpstream, fmt.Errorf("read response: %w", err))
	}
	if res.StatusCode != http.StatusOK {
		return &web.Error{Kind: web.KindUpstream,
			Err: fmt.Errorf("firecrawl returned HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(data)))}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("decode response: %w", err)}
	}
	return nil
}

// failed is err as kind, or the bare context error once ctx is done.
func failed(ctx context.Context, kind web.ErrorKind, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &web.Error{Kind: kind, Err: err}
}
