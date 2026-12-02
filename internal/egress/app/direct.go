package app

import (
	"context"
	"errors"
	"iter"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
)

// DirectTransport makes one attempt from the server. It does not retry or
// follow redirects (a 3xx is returned as is), writes r.Auth into the
// outgoing header as the last step, checks every dialed IP with
// domain.CheckDialAddr under p, and on failure reports only the furthest
// SendPhase it reached. Errors it yields from the body are raw.
type DirectTransport interface {
	Do(ctx context.Context, r domain.Request, p domain.NetPolicy) (*egress.Response, domain.SendPhase, error)
}

// DirectSender is the server location's egress.Sender. All failure
// classification for direct sends happens here, so MaybeSent has one rule.
type DirectSender struct {
	transport DirectTransport
	policy    domain.NetPolicy
}

// NewDirectSender builds the server Sender; host chooses p per deployment.
func NewDirectSender(tr DirectTransport, p domain.NetPolicy) *DirectSender {
	return &DirectSender{transport: tr, policy: p}
}

// Ready: the server can always send.
func (d *DirectSender) Ready(context.Context, egress.Target) egress.Readiness {
	return domain.DirectReadiness()
}

// Send validates r and makes the one attempt. A failure before a
// connection was acquired is Unreachable with MaybeSent=false; after it,
// Interrupted with MaybeSent=true. A refusal the transport already
// classified (a blocked private address) is returned as is.
func (d *DirectSender) Send(ctx context.Context, t egress.Target, r egress.Request) (*egress.Response, error) {
	if t.Location != domain.LocationServer {
		return nil, domain.Refuse(domain.ReasonLocationInvalid, string(t.Location))
	}
	if err := domain.ValidateRequest(r); err != nil {
		return nil, err
	}
	pol := d.policy
	if r.BlockPrivateNetworks {
		pol.BlockPrivateNetworks = true
	}
	resp, reached, err := d.transport.Do(ctx, r, pol)
	if err != nil {
		return nil, classify(reached, err)
	}
	resp.Body = interruptedBody(resp.Body)
	return resp, nil
}

func classify(reached domain.SendPhase, err error) error {
	var e *domain.Error
	if errors.As(err, &e) {
		return e
	}
	return domain.ClassifyDirectFailure(reached, "").AsError(err)
}

// interruptedBody turns a raw body error into Interrupted, MaybeSent=true:
// the head arrived, so the request reached upstream. The cause stays
// reachable through errors.Is (context.Canceled after a cancel).
func interruptedBody(body iter.Seq2[[]byte, error]) iter.Seq2[[]byte, error] {
	if body == nil {
		return nil
	}
	return func(yield func([]byte, error) bool) {
		for chunk, err := range body {
			if err != nil {
				yield(nil, classify(domain.PhaseStreaming, err))
				return
			}
			if !yield(chunk, nil) {
				return
			}
		}
	}
}
