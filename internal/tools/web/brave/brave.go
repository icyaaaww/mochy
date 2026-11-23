// Package brave is the Brave Search API provider of web.Searcher. Search
// gets <base>/web/search with the key in the X-Subscription-Token header
// and the query in q and count, and maps web.results to hits. Checked
// against the API reference: count is 1-20, and there is no domain filter
// parameter, so the filters go into the query text as site: operators and
// the hits are filtered by domain again, since the operators are a hint
// the engine may not honour fully. Descriptions carry highlight markup
// (<strong>) and HTML entities, which are removed. Only search is
// provided; WebFetch fetches directly. The only connection is to the
// operator's endpoint, made like any other configured upstream: through
// the proxy environment, not the WebFetch dial guard.
package brave

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
)

const (
	// DefaultBaseURL is the API used when Config.BaseURL is empty.
	DefaultBaseURL = "https://api.search.brave.com/res/v1"
	// maxCount is the most results one request may ask for.
	maxCount    = 20
	httpTimeout = 30 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("brave: an API key is required")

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

var _ web.Searcher = (*Backend)(nil)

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

type searchResponse struct {
	Web struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
		} `json:"results"`
	} `json:"web"`
}

func (s *Backend) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	if q.Text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty query or non-positive limit")}
	}
	params := url.Values{"q": {queryText(q)}, "count": {strconv.Itoa(min(q.Limit, maxCount))}}
	var resp searchResponse
	if err := s.get(ctx, "/web/search?"+params.Encode(), &resp); err != nil {
		return nil, err
	}
	hits := make([]web.SearchHit, 0, min(q.Limit, len(resp.Web.Results)))
	for _, r := range resp.Web.Results {
		if len(hits) == q.Limit {
			break
		}
		if !hosted.AdmitsURL(q, r.URL) {
			continue
		}
		hits = append(hits, web.SearchHit{Title: r.Title, URL: r.URL, Snippet: plainText(r.Description)})
	}
	return hits, nil
}

// queryText is q.Text with the domain filters as site: operators: any of
// the allowed domains (grouped so AND binds tighter than OR), none of the
// blocked ones.
func queryText(q web.SearchQuery) string {
	var b strings.Builder
	b.WriteString(q.Text)
	if len(q.AllowedDomains) == 1 {
		b.WriteString(" site:" + q.AllowedDomains[0])
	} else if len(q.AllowedDomains) > 1 {
		b.WriteString(" (")
		for i, d := range q.AllowedDomains {
			if i > 0 {
				b.WriteString(" OR ")
			}
			b.WriteString("site:" + d)
		}
		b.WriteByte(')')
	}
	for _, d := range q.BlockedDomains {
		b.WriteString(" -site:" + d)
	}
	return b.String()
}

var tag = regexp.MustCompile(`<[^>]*>`)

// plainText is s without markup tags and with entities decoded.
func plainText(s string) string {
	return html.UnescapeString(tag.ReplaceAllString(s, ""))
}

// get requests path and decodes the answer into out.
func (s *Backend) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
	if err != nil {
		return &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", s.key.Reveal())
	return hosted.Do(ctx, s.client, req, "brave", hosted.MaxResponseBytes, out)
}
