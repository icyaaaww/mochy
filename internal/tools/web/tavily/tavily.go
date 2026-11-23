// Package tavily is the Tavily provider of web.Searcher and web.Fetcher.
// Search posts
// <base>/search with the key as a bearer token and maps results to hits.
// Checked against the API reference: the body takes query, max_results
// (default 5, 0-20), include_domains and exclude_domains, and each result's
// content is its query-relevant snippet. Fetch posts <base>/extract for one
// page as markdown. The only connection is to the operator's endpoint,
// made like any other configured upstream: through the proxy environment,
// not the WebFetch dial guard.
package tavily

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
	DefaultBaseURL = "https://api.tavily.com"
	// maxResults is the most results one request may ask for.
	maxResults  = 20
	httpTimeout = 30 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("tavily: an API key is required")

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
	MaxResults     int      `json:"max_results"`
	IncludeDomains []string `json:"include_domains,omitempty"`
	ExcludeDomains []string `json:"exclude_domains,omitempty"`
}

type searchResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

func (s *Backend) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	if q.Text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty query or non-positive limit")}
	}
	var resp searchResponse
	err := s.post(ctx, "/search", hosted.MaxResponseBytes, searchRequest{Query: q.Text, MaxResults: min(q.Limit, maxResults),
		IncludeDomains: q.AllowedDomains, ExcludeDomains: q.BlockedDomains}, &resp)
	if err != nil {
		return nil, err
	}
	hits := make([]web.SearchHit, 0, min(q.Limit, len(resp.Results)))
	for _, r := range resp.Results[:min(q.Limit, len(resp.Results))] {
		hits = append(hits, web.SearchHit{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return hits, nil
}

type extractRequest struct {
	URLs           []string `json:"urls"`
	Format         string   `json:"format"`
	IncludeFavicon bool     `json:"include_favicon"`
}

type extractResponse struct {
	Results []struct {
		URL        string `json:"url"`
		RawContent string `json:"raw_content"`
		Favicon    string `json:"favicon"`
	} `json:"results"`
	FailedResults []struct {
		URL   string `json:"url"`
		Error string `json:"error"`
	} `json:"failed_results"`
}

// Fetch posts <base>/extract for r.URL as markdown. Tavily answers 200
// when a page fails and lists it in failed_results; that, or no result, is
// KindUpstream naming the reason. Tavily reports no page title or status,
// so Title is empty and Status 200.
func (s *Backend) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	if err := hosted.CheckFetch(r); err != nil {
		return web.FetchResponse{}, err
	}
	var resp extractResponse
	err := s.post(ctx, "/extract", hosted.FetchResponseLimit(r.MaxBytes),
		extractRequest{URLs: []string{r.URL}, Format: "markdown", IncludeFavicon: true}, &resp)
	if err != nil {
		return web.FetchResponse{}, err
	}
	if len(resp.FailedResults) > 0 {
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream,
			Err: fmt.Errorf("tavily could not extract %s: %s", r.URL, cmp.Or(resp.FailedResults[0].Error, "unknown error"))}
	}
	if len(resp.Results) == 0 {
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("tavily returned no content for %s", r.URL)}
	}
	p := resp.Results[0]
	return hosted.Extracted(r, p.URL, 0, p.RawContent, "", p.Favicon), nil
}

// post sends body as JSON to path and decodes the answer into out.
func (s *Backend) post(ctx context.Context, path string, limit int64, body, out any) error {
	return hosted.PostJSON(ctx, s.client, s.base+path, map[string]string{"Authorization": "Bearer " + s.key.Reveal()}, body, "tavily", limit, out)
}
