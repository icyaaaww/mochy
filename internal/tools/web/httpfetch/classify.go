package httpfetch

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/tools/web"
)

// classify maps a transport error to the port's error kinds. connected
// tells whether the failing hop had obtained a connection (after TLS), which
// separates an unreachable host from an upstream that answered unusably.
func classify(ctx context.Context, err error, connected bool) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case web.IsBlocked(err):
		return &web.Error{Kind: web.KindBlocked, Err: err}
	case errors.Is(err, errTooManyRedirects):
		return &web.Error{Kind: web.KindUpstream, Err: err}
	case connected:
		return &web.Error{Kind: web.KindUpstream, Err: err}
	}
	return &web.Error{Kind: web.KindUnreachable, Err: err}
}
