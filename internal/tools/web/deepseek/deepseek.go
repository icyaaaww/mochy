// Package deepseek is the DeepSeek Search & Fetch API provider of
// web.Searcher and web.Fetcher. Search posts <base>/v1/tools/search with
// the key as a bearer token and maps results to hits. Checked against the
// API reference: count is 1-50, query is 1-128 Unicode characters (cannot
// be all whitespace), and there is no separate domain filter field, so
// filters go into query as site:/-site: operators while they fit within
// 128 runes and hits are filtered by domain again on the way out. Each
// result's model-oriented summary becomes the snippet, falling back to
// snippet when summary is empty. Fetch posts <base>/v1/tools/fetch for one
// page as markdown. The only connection is to the operator's endpoint,
// made like any other configured upstream: through the proxy environment,
// not the WebFetch dial guard.
package deepseek

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
)

const (
	// DefaultBaseURL is the API used when Config.BaseURL is empty.
	DefaultBaseURL = "https://api.deepseek.com"
	// maxCount is the most results one search request may ask for.
	maxCount = 50
	// maxQueryRunes is the API's Unicode character limit for query.
	maxQueryRunes = 128
	httpTimeout   = 30 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("deepseek: an API key is required")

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
	Query string `json:"query"`
	Count int    `json:"count"`
}

type searchResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Snippet string `json:"snippet"`
		Summary string `json:"summary"`
	} `json:"results"`
}

func (s *Backend) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	text := strings.TrimSpace(q.Text)
	if text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty query or non-positive limit")}
	}
	if runes := utf8.RuneCountInString(text); runes > maxQueryRunes {
		return nil, &web.Error{Kind: web.KindInvalid,
			Err: fmt.Errorf("query exceeds %d characters (%d); shorten the query and retry", maxQueryRunes, runes)}
	}
	var resp searchResponse
	err := s.post(ctx, "/v1/tools/search", hosted.MaxResponseBytes,
		searchRequest{Query: queryText(text, q), Count: min(q.Limit, maxCount)}, &resp)
	if err != nil {
		return nil, err
	}
	if resp.Results == nil {
		return nil, &web.Error{Kind: web.KindUpstream, Err: errors.New("deepseek search response missing results array")}
	}
	hits := make([]web.SearchHit, 0, min(q.Limit, len(resp.Results)))
	for _, r := range resp.Results {
		if len(hits) == q.Limit {
			break
		}
		if !hosted.AdmitsURL(q, r.URL) {
			continue
		}
		hits = append(hits, web.SearchHit{Title: r.Title, URL: r.URL, Snippet: cmp.Or(r.Summary, r.Snippet)})
	}
	return hits, nil
}

// queryText appends domain site:/-site: hints to text while staying within
// maxQueryRunes. DeepSeek's Search API does not list parentheses as a query
// operator and documents multiple allowed sites as unparenthesized
// "site:a OR site:b", appended only when the whole group fits so an OR list is
// never partially dropped; blocked domains are appended while each fits.
// Post-filtering with hosted.AdmitsURL always enforces the full domain lists.
func queryText(text string, q web.SearchQuery) string {
	runes := utf8.RuneCountInString(text)
	var b strings.Builder
	b.WriteString(text)

	var allowed []string
	for _, d := range q.AllowedDomains {
		if d = strings.TrimSpace(d); d != "" {
			allowed = append(allowed, "site:"+d)
		}
	}
	if len(allowed) > 0 {
		clause := " " + strings.Join(allowed, " OR ")
		if n := utf8.RuneCountInString(clause); runes+n <= maxQueryRunes {
			b.WriteString(clause)
			runes += n
		}
	}
	for _, d := range q.BlockedDomains {
		if d = strings.TrimSpace(d); d == "" {
			continue
		}
		term := " -site:" + d
		if n := utf8.RuneCountInString(term); runes+n <= maxQueryRunes {
			b.WriteString(term)
			runes += n
		}
	}
	return b.String()
}

type fetchRequest struct {
	URL string `json:"url"`
}

type fetchResponse struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

// Fetch posts <base>/v1/tools/fetch for r.URL as markdown. The API reports
// title and content without a final URL or status code, so FinalURL is r.URL
// and Status is 200; an empty content field is KindUpstream.
func (s *Backend) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	if err := hosted.CheckFetch(r); err != nil {
		return web.FetchResponse{}, err
	}
	var resp fetchResponse
	err := s.post(ctx, "/v1/tools/fetch", hosted.FetchResponseLimit(r.MaxBytes), fetchRequest{URL: r.URL}, &resp)
	if err != nil {
		return web.FetchResponse{}, err
	}
	if resp.Content == "" {
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("deepseek returned no content for %s", r.URL)}
	}
	return hosted.Extracted(r, "", 0, resp.Content, resp.Title, ""), nil
}

// post sends body as JSON to path and decodes the answer into out.
func (s *Backend) post(ctx context.Context, path string, limit int64, body, out any) error {
	return hosted.PostJSON(ctx, s.client, s.base+path, map[string]string{"Authorization": "Bearer " + s.key.Reveal()}, body, "deepseek", limit, out)
}
