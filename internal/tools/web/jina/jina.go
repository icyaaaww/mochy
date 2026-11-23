// Package jina is the Jina Reader provider of web.Fetcher; Jina offers no
// search here. Fetch posts the page's URL as a form to <base>/ with the key
// as a bearer token and asks for JSON, whose data holds the page's title,
// final URL, status and content as markdown (checked against the live API:
// a page that cannot be read is a non-200 answer whose readableMessage says
// why). A form body carries any URL, fragment included, without escaping
// it into a path. The only connection is to the provider's endpoint
// (tools/web/hosted).
package jina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/hosted"
)

const (
	// DefaultBaseURL is the API used when Config.BaseURL is empty.
	DefaultBaseURL = "https://r.jina.ai"
	httpTimeout    = 60 * time.Second
)

// ErrNoAPIKey: Config.APIKey is empty.
var ErrNoAPIKey = errors.New("jina: an API key is required")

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

var _ web.Fetcher = (*Backend)(nil)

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

type readResponse struct {
	Data *struct {
		Title      string `json:"title"`
		URL        string `json:"url"`
		FinalURL   string `json:"finalUrl"`
		Content    string `json:"content"`
		HTTPStatus int    `json:"httpStatus"`
	} `json:"data"`
}

type errorResponse struct {
	ReadableMessage string `json:"readableMessage"`
	Message         string `json:"message"`
}

// Fetch reads r.URL's content as markdown. The page's status is Status,
// 200 when Jina reports none; a page Jina cannot read is KindUpstream with
// its reason.
func (s *Backend) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	if err := hosted.CheckFetch(r); err != nil {
		return web.FetchResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/", strings.NewReader(url.Values{"url": {r.URL}}.Encode()))
	if err != nil {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid, Err: err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.key.Reveal())
	var resp readResponse
	if err := hosted.Do(ctx, s.client, req, "jina", hosted.FetchResponseLimit(r.MaxBytes), &resp); err != nil {
		var se *hosted.StatusError
		if errors.As(err, &se) {
			return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream,
				Err: fmt.Errorf("jina could not read %s: HTTP %d: %s", r.URL, se.Code, reason(se.Body))}
		}
		return web.FetchResponse{}, err
	}
	if resp.Data == nil {
		return web.FetchResponse{}, &web.Error{Kind: web.KindUpstream, Err: fmt.Errorf("jina returned no content for %s", r.URL)}
	}
	d := resp.Data
	final := d.FinalURL
	if final == "" {
		final = d.URL
	}
	return hosted.Extracted(r, final, d.HTTPStatus, d.Content, d.Title, ""), nil
}

// reason is the message of an error answer, else its body.
func reason(body string) string {
	var e errorResponse
	if json.Unmarshal([]byte(body), &e) == nil {
		if e.ReadableMessage != "" {
			return e.ReadableMessage
		}
		if e.Message != "" {
			return e.Message
		}
	}
	return body
}
