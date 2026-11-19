package webtest_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/webtest"
)

// The reference providers below are the smallest correct implementations;
// running the suite against them checks the suite, not a product provider.

var errTooManyRedirects = errors.New("too many redirects")

type refFetcher struct{ c *http.Client }

func newRefFetcher(t *testing.T, dial web.DialFunc) web.Fetcher {
	tr := &http.Transport{DialContext: dial}
	t.Cleanup(tr.CloseIdleConnections)
	return refFetcher{&http.Client{Transport: tr,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > 5 {
				return errTooManyRedirects
			}
			return nil
		}}}
}

func (f refFetcher) Fetch(ctx context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid, Err: errors.New("unsupported URL " + r.URL)}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return web.FetchResponse{}, &web.Error{Kind: web.KindInvalid, Err: err}
	}
	resp, err := f.c.Do(req)
	if err != nil {
		return web.FetchResponse{}, classify(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, r.MaxBytes+1))
	if err != nil {
		return web.FetchResponse{}, classify(ctx, err)
	}
	truncated := int64(len(body)) > r.MaxBytes
	if truncated {
		body = body[:r.MaxBytes]
	}
	return web.FetchResponse{FinalURL: resp.Request.URL.String(), Status: resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"), Body: body, Truncated: truncated}, nil
}

func classify(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errTooManyRedirects):
		return &web.Error{Kind: web.KindUpstream, Err: err}
	case web.IsBlocked(err):
		return &web.Error{Kind: web.KindBlocked, Err: err}
	}
	return &web.Error{Kind: web.KindUnreachable, Err: err}
}

func TestRunFetcher(t *testing.T) { webtest.RunFetcher(t, newRefFetcher) }

// refSearcher speaks a toy JSON format: GET /search?q=&n= -> {"hits":[...]}.
type refSearcher struct {
	base string
	c    *http.Client
}

type wireHits struct {
	Hits []web.SearchHit `json:"hits"`
}

func (s refSearcher) Search(ctx context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	if q.Text == "" || q.Limit <= 0 {
		return nil, &web.Error{Kind: web.KindInvalid, Err: errors.New("empty text or non-positive limit")}
	}
	u := s.base + "/search?" + url.Values{"q": {q.Text}, "n": {strconv.Itoa(q.Limit)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &web.Error{Kind: web.KindInvalid, Err: err}
	}
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, classify(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &web.Error{Kind: web.KindUpstream, Err: errors.New(resp.Status)}
	}
	var w wireHits
	if err := json.NewDecoder(resp.Body).Decode(&w); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &web.Error{Kind: web.KindUpstream, Err: err}
	}
	return w.Hits[:min(q.Limit, len(w.Hits))], nil
}

type jsonFixture struct{}

func (jsonFixture) EncodeHits(hits []web.SearchHit) (int, string, []byte) {
	b, _ := json.Marshal(wireHits{hits})
	return http.StatusOK, "application/json", b
}

func (jsonFixture) Malformed() (int, string, []byte) {
	return http.StatusOK, "application/json", []byte(`{"hits":[{"title":`)
}

func (jsonFixture) ServerError() (int, string, []byte) {
	return http.StatusBadGateway, "application/json", []byte(`{"error":"upstream"}`)
}

func TestRunSearcher(t *testing.T) {
	webtest.RunSearcher(t, func(t *testing.T, baseURL string) web.Searcher {
		tr := &http.Transport{}
		t.Cleanup(tr.CloseIdleConnections)
		return refSearcher{base: baseURL, c: &http.Client{Transport: tr}}
	}, jsonFixture{})
}
