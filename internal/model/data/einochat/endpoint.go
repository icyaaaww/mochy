package einochat

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/mochyai/mochy/internal/model/domain"
)

// withEndpoint makes rt send every request to endpoint instead of the URL
// the SDK built (domain.EndpointFull, old provider.withEndpoint): {model}
// is model, path-escaped; {method} is what follows the last ':' of the
// SDK's path (Gemini's generateContent or streamGenerateContent). Query
// parameters the SDK added, such as Gemini's alt=sse, are kept unless
// endpoint sets the same ones. It wraps this attempt's transport only, so
// egress sees and checks the rewritten URL.
func withEndpoint(rt http.RoundTripper, endpoint, model string) http.RoundTripper {
	if endpoint == "" {
		return rt
	}
	escaped := (&url.URL{Path: model}).EscapedPath()
	return endpointTransport{next: rt, endpoint: strings.ReplaceAll(endpoint, domain.PlaceholderModel, escaped)}
}

type endpointTransport struct {
	next     http.RoundTripper
	endpoint string // with {model} filled
}

func (t endpointTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	method := ""
	if i := strings.LastIndex(req.URL.Path, ":"); i >= 0 {
		method = req.URL.Path[i+1:]
	}
	target, err := url.Parse(strings.ReplaceAll(t.endpoint, domain.PlaceholderMethod, method))
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("einochat: endpoint: %w", err)
	}
	if extra := req.URL.Query(); len(extra) > 0 {
		q := target.Query()
		for k, v := range extra {
			if !q.Has(k) {
				q[k] = v
			}
		}
		target.RawQuery = q.Encode()
	}
	out := req.Clone(req.Context())
	out.URL, out.Host = target, ""
	return t.next.RoundTrip(out)
}
