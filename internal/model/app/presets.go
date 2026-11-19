package app

import (
	"net/http"

	"github.com/mochyai/mochy/internal/model/domain"
)

// presetHeader is the known channel's headers for a channel at baseURL,
// with this deployment's site address; nil for any other channel. They go
// on every request model sends the channel (main #161): its chat calls and
// its probes. egress is not told of them: they are request content.
func presetHeader(baseURL, site string) http.Header {
	p, ok := domain.MatchPreset(baseURL)
	if !ok {
		return nil
	}
	var h http.Header
	for k, v := range p.RequestHeaders(site) {
		if h == nil {
			h = http.Header{}
		}
		h.Set(k, v)
	}
	return h
}

// withHeader sets h on every request rt sends; rt itself when h is empty.
func withHeader(rt http.RoundTripper, h http.Header) http.RoundTripper {
	if len(h) == 0 {
		return rt
	}
	return headerTransport{next: rt, h: h}
}

type headerTransport struct {
	next http.RoundTripper
	h    http.Header
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if r.Header == nil {
		r.Header = http.Header{}
	}
	for k, v := range t.h {
		r.Header[k] = append([]string(nil), v...)
	}
	return t.next.RoundTrip(r)
}
