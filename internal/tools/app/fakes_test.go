//go:build darwin || linux

package app_test

import (
	"context"
	"io"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/web"
)

type fakeSearcher struct{}

func (fakeSearcher) Search(_ context.Context, q web.SearchQuery) ([]web.SearchHit, error) {
	var hits []web.SearchHit
	for i := range q.Limit {
		hits = append(hits, web.SearchHit{Title: q.Text, URL: "https://e.x/" + string(rune('a'+i)), Snippet: "s"})
	}
	return hits, nil
}

type fakeFetcher struct{}

// Fetch answers by URL: /html, /page, /hosted, /json, /png, /404, /big;
// anything else is blocked.
func (fakeFetcher) Fetch(_ context.Context, r web.FetchRequest) (web.FetchResponse, error) {
	resp := web.FetchResponse{FinalURL: r.URL, Status: 200}
	switch {
	case strings.HasSuffix(r.URL, "/html"):
		resp.ContentType = "text/html; charset=utf-8"
		resp.Body = []byte("<html><head><style>p{}</style><script>x()</script></head>" +
			"<body><h1>Title</h1><p>Fish &amp; chips</p><!-- c --></body></html>")
	case strings.HasSuffix(r.URL, "/page"):
		resp.FinalURL, resp.ContentType = "https://e.x/docs/page", "text/html"
		resp.Body = []byte(`<html><head><title> The
  Page </title><link rel="stylesheet" href="/s.css"><link rel="shortcut icon" href="/fav.ico"></head>` +
			`<body><p>See <a href="../a">the docs</a>.</p></body></html>`)
	case strings.HasSuffix(r.URL, "/hosted"):
		resp.FinalURL, resp.ContentType, resp.Body = r.URL+"/", "text/markdown", []byte("# Hosted\n\nmain content")
		resp.Title, resp.Favicon = "Hosted", "https://e.x/h.ico"
	case strings.HasSuffix(r.URL, "/json"):
		resp.ContentType, resp.Body = "application/json", []byte(`{"a":1}`)
	case strings.HasSuffix(r.URL, "/png"):
		resp.ContentType, resp.Body = "image/png", []byte{0x89, 'P'}
	case strings.HasSuffix(r.URL, "/404"):
		resp.Status, resp.ContentType, resp.Body = 404, "text/plain", []byte("no such page, try /docs")
	case strings.HasSuffix(r.URL, "/big"):
		resp.ContentType = "text/plain"
		resp.Body = []byte(strings.Repeat("x", int(min(r.MaxBytes, 3<<20))))
		resp.Truncated = r.MaxBytes < 3<<20
	default:
		return web.FetchResponse{}, &web.Error{Kind: web.KindBlocked}
	}
	return resp, nil
}

type fakeFiles map[string]string

var _ app.CloudReader = fakeFiles(nil)

func (f fakeFiles) Read(_ context.Context, o kernel.OwnerID, p filesdomain.Path, _, _ int64) (filesdomain.EntryView, io.ReadCloser, error) {
	body, ok := f[string(o)+"/"+p.String()]
	if !ok {
		return filesdomain.EntryView{}, nil, filesdomain.ErrNotFound
	}
	return filesdomain.EntryView{Path: p, MediaType: "text/plain", Size: int64(len(body))}, io.NopCloser(strings.NewReader(body)), nil
}

type fakeHistory []wire.Node
