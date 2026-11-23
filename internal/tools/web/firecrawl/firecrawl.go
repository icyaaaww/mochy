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
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
)

const (
	// DefaultBaseURL is the API used when Config.BaseURL is empty.
	DefaultBaseURL = "https://api.firecrawl.dev/v2"
	// httpTimeout is longer than Firecrawl's own 60s scrape timeout.
	httpTimeout = 70 * time.Second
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
	return &Backend{key: cfg.APIKey, base: strings.TrimRight(base, "/"),
		client: hosted.Client(httpTimeout)}, nil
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
	err := s.post(ctx, "/search", hosted.MaxResponseBytes, searchRequest{Query: q.Text, Limit: q.Limit,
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
	if err := hosted.CheckFetch(r); err != nil {
		return web.FetchResponse{}, err
	}
	var resp scrapeResponse
	err := s.post(ctx, "/scrape", hosted.FetchResponseLimit(r.MaxBytes),
		scrapeRequest{URL: r.URL, Formats: []map[string]string{{"type": "markdown"}}, OnlyMainContent: true}, &resp)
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
	return hosted.Extracted(r, m.SourceURL, m.StatusCode, resp.Data.Markdown, m.Title, m.Favicon), nil
}

func orUnknown(msg string) string { return cmp.Or(msg, "unknown error") }

// post sends body as JSON to path and decodes the answer into out.
func (s *Backend) post(ctx context.Context, path string, limit int64, body, out any) error {
	return hosted.PostJSON(ctx, s.client, s.base+path, map[string]string{"Authorization": "Bearer " + s.key.Reveal()}, body, "firecrawl", limit, out)
}
