// Package egress is the definition package of the egress seam: the Sender
// every model HTTP request leaves through, and the RoundTripper that plugs
// it into the model clients.
package egress

import (
	"context"
	"errors"
	"iter"
	"net/http"
)

// Sender sends one built model HTTP request from t.Location. One Send makes
// at most one upstream attempt: no internal retry, no redirect following.
// Safe for concurrent use.
type Sender interface {
	// Ready reads committed durable state only, so every process gives the
	// same answer for the same state. Advisory: Send checks again. It does
	// not use t.Caller.
	Ready(ctx context.Context, t Target) Readiness
	// Send returns once the response head arrives; a non-2xx status is a
	// Response, not an error. A failure is an *Error whose MaybeSent is
	// false only when the request provably never reached upstream. The
	// caller must drain Body, break out of it, or cancel ctx.
	Send(ctx context.Context, t Target, r Request) (*Response, error)
}

// Response is an upstream response. Body can be consumed once.
type Response struct {
	Status int
	Header http.Header
	Body   iter.Seq2[[]byte, error]
}

// NotSent reports whether err proves the request never reached upstream:
// it holds an *Error with MaybeSent=false. It is the only basis for safely
// resending after a transport error.
func NotSent(err error) bool {
	var e *Error
	return errors.As(err, &e) && !e.MaybeSent
}
