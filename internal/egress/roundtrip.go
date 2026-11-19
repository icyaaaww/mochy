package egress

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ErrBindingUsed: a RoundTripper binding already made its one round trip.
var ErrBindingUsed = errors.New("egress: round tripper binding already used")

// MaxErrBody bounds Observation.ErrBody.
const MaxErrBody = 64 << 10

// RequestTemplate is what one binding adds to the SDK's *http.Request.
type RequestTemplate struct {
	ID kernel.RequestID
	// BaseURL is the channel's base URL, redacted (RedactURL); Bound is
	// what the request must stay within (Request.Bound).
	BaseURL string
	Bound   string
	Attempt Attempt
	Auth    Auth
	Slot    AuthSlot
	Header  http.Header // location-specific headers, no credential
}

// Observation is what the RoundTripper saw, for model/domain.ClassifyHTTP.
// It is complete once the SDK has closed or drained the response body.
// The fields are final when RoundTrip returns; only the error that cuts a
// body is recorded later, on the goroutine reading it, so it is read with Err.
type Observation struct {
	Sent       bool
	Status     int
	RetryAfter string
	ErrBody    []byte // first MaxErrBody bytes of a non-2xx body
	mu         sync.Mutex
	err        error
}

// Err is the error that failed the send or cut the body; nil for none.
func (o *Observation) Err() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *Observation) setErr(err error) {
	o.mu.Lock()
	o.err = err
	o.mu.Unlock()
}

// RoundTripper wraps s as the HTTPClient.Transport of an eino-ext client.
// The returned value is one binding and allows one RoundTrip. The client
// must not follow redirects itself: a 3xx is returned to it as is, and a
// followed redirect would be a second RoundTrip, which fails.
func RoundTripper(s Sender, t Target, tpl RequestTemplate, obs *Observation) http.RoundTripper {
	if obs == nil {
		obs = new(Observation)
	}
	return &binding{s: s, t: t, tpl: tpl, obs: obs}
}

type binding struct {
	s    Sender
	t    Target
	tpl  RequestTemplate
	obs  *Observation
	used atomic.Bool
}

func (b *binding) RoundTrip(hr *http.Request) (*http.Response, error) {
	if !b.used.CompareAndSwap(false, true) {
		closeBody(hr)
		return nil, &Error{Kind: KindBlocked, Reason: ReasonInvalidRequest,
			Err: fmt.Errorf("%w: %w", domain.ErrInvalidRequest, ErrBindingUsed)}
	}
	r, err := b.request(hr)
	if err != nil {
		b.obs.setErr(err)
		return nil, err
	}
	resp, err := b.s.Send(hr.Context(), b.t, r)
	b.obs.Sent = !NotSent(err)
	if err != nil {
		b.obs.setErr(err)
		return nil, err
	}
	b.obs.Status = resp.Status
	b.obs.RetryAfter = resp.Header.Get("Retry-After")
	body := newBodyReader(resp.Body, b.obs)
	if resp.Status < 200 || resp.Status > 299 {
		body.mirror()
	}
	return httpResponse(hr, resp, body), nil
}

// request assembles the Request: the SDK's request minus the placeholder,
// plus the template. The real credential is only in Auth.
func (b *binding) request(hr *http.Request) (Request, error) {
	defer closeBody(hr)
	h := hr.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	u := *hr.URL
	q, err := b.tpl.Slot.TakePlaceholder(h, u.RawQuery)
	if err != nil {
		return Request{}, err
	}
	u.RawQuery = q
	for k, v := range b.tpl.Header {
		h[http.CanonicalHeaderKey(k)] = append([]string(nil), v...)
	}
	var body []byte
	if hr.Body != nil {
		if body, err = io.ReadAll(hr.Body); err != nil {
			return Request{}, &Error{Kind: KindBlocked, Reason: ReasonInvalidRequest,
				Err: fmt.Errorf("%w: read request body: %w", domain.ErrInvalidRequest, err)}
		}
	}
	return Request{ID: b.tpl.ID, Method: hr.Method, URL: u.String(), BaseURL: b.tpl.BaseURL, Bound: b.tpl.Bound, Header: h, Body: body,
		Auth: b.tpl.Auth, Attempt: b.tpl.Attempt}, nil
}

func closeBody(hr *http.Request) {
	if hr.Body != nil {
		hr.Body.Close()
	}
}

func httpResponse(hr *http.Request, resp *Response, body io.ReadCloser) *http.Response {
	h := resp.Header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", resp.Status, http.StatusText(resp.Status)),
		StatusCode:    resp.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          body,
		ContentLength: -1,
		Request:       hr,
	}
}
