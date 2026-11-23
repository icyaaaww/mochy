// Package exa is the Exa provider of web.Searcher and web.Fetcher. Search posts
// <base>/search with the key in the x-api-key header and maps results to
// hits. Checked against the API reference: the body takes query,
// numResults (default 10, up to 100), includeDomains and excludeDomains
// (subdomains included), and contents.highlights asks for query-relevant
// excerpts of each page, which become the snippet; a result without
// highlights has none. Fetch posts <base>/contents for one page's text.
// The only connection is to the operator's endpoint, made like
// any other configured upstream: through the proxy environment, not the
// WebFetch dial guard.
package exa

import (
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
	DefaultBaseURL = "https://api.exa.ai"
	httpTimeout    = 30 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("exa: an API key is required")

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
	NumResults     int      `json:"numResults"`
	IncludeDomains []string `json:"includeDomains,omitempty"`
	ExcludeDomains []string `json:"excludeDomains,omitempty"`
	Contents       contents `json:"contents"`
}

type contents struct {
	Highlights bool `json:"highlights"`
}

type searchResponse struct {
	Results []struct {
		Title      string   `json:"title"`
		URL        string   `json:"url"`
		Highlights []string `json:"highlights"`
	} `json:"results"`
}

func (s *Backend) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	if q.Text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty query or non-positive limit")}
	}
	var resp searchResponse
	err := s.post(ctx, "/search", hosted.MaxResponseBytes, searchRequest{Query: q.Text, NumResults: q.Limit,
		IncludeDomains: q.AllowedDomains, ExcludeDomains: q.BlockedDomains, Contents: contents{Highlights: true}}, &resp)
	if err != nil {
		return nil, err
	}
	hits := make([]web.SearchHit, 0, min(q.Limit, len(resp.Results)))
	for _, r := range resp.Results[:min(q.Limit, len(resp.Results))] {
		hits = append(hits, web.SearchHit{Title: r.Title, URL: r.URL, Snippet: strings.Join(r.Highlights, " … ")})
	}
	return hits, nil
}

type contentsRequest struct {
	URLs []string    `json:"urls"`
	Text contentText `json:"text"`
}

type contentText struct {
	MaxCharacters int64 `json:"maxCharacters"`
}

type contentsResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Favicon string `json:"favicon"`
		Text    string `json:"text"`
	} `json:"results"`
	Statuses []struct {
		Status string `json:"status"`
		Error  *struct {
			Tag            string `json:"tag"`
			HTTPStatusCode *int   `json:"httpStatusCode"`
		} `json:"error"`
	} `json:"statuses"`
}

// Fetch posts <base>/contents for r.URL's text, asking for r.MaxBytes+1
// characters so a page Exa cuts at the cap still exceeds r.MaxBytes and
// gets marked Truncated by hosted.Extracted. Exa answers 200 when a page
// fails and reports it in the URL's status; that, or no result, is
// KindUpstream naming the reason. Exa reports no status for a page it
// read, so Status is 200.
func (s *Backend) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	if err := hosted.CheckFetch(r); err != nil {
		return web.FetchResponse{}, err
	}
	var resp contentsResponse
	err := s.post(ctx, "/contents", hosted.FetchResponseLimit(r.MaxBytes),
		contentsRequest{URLs: []string{r.URL}, Text: contentText{MaxCharacters: r.MaxBytes + 1}}, &resp)
	if err != nil {
		return web.FetchResponse{}, err
	}
	if len(resp.Statuses) > 0 && resp.Statuses[0].Status != "success" {
		reason := resp.Statuses[0].Status
		if e := resp.Statuses[0].Error; e != nil {
			reason = e.Tag
			if e.HTTPStatusCode != nil {
				reason = fmt.Sprintf("%s (HTTP %d)", e.Tag, *e.HTTPStatusCode)
			}
		}
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("exa could not read %s: %s", r.URL, reason)}
	}
	if len(resp.Results) == 0 {
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("exa returned no content for %s", r.URL)}
	}
	p := resp.Results[0]
	return hosted.Extracted(r, p.URL, 0, p.Text, p.Title, p.Favicon), nil
}

// post sends body as JSON to path and decodes the answer into out.
func (s *Backend) post(ctx context.Context, path string, limit int64, body, out any) error {
	return hosted.PostJSON(ctx, s.client, s.base+path, map[string]string{"x-api-key": s.key.Reveal()}, body, "exa", limit, out)
}
