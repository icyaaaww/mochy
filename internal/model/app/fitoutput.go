package app

import (
	"context"
	"errors"

	"github.com/cloudwego/eino/schema"

	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// fitOutput is the budget to ask for again after a failure, before any
// chunk, of an attempt that asked for its format's own: the one a client's
// OutputTooLong named; zero for any other failure, and once asked for, so
// a second rejection fails as the overflow it classifies as.
func fitOutput(a *attempt, err error) int {
	var fit *OutputTooLong
	if a.maxOutput != 0 || !errors.As(err, &fit) {
		return 0
	}
	return fit.MaxOutput
}

// reopenFitted closes the rejected attempt's usage row and starts the same
// candidate again asking for maxOutput, as the old adapter retried inside
// one call: not announced, not the channel's outcome, nothing switches.
func (m *candidateModel) reopenFitted(ctx context.Context, a *attempt, cause error, input []*schema.Message,
	maxOutput int) (*attempt, error) {
	a.ended()
	f := a.failure(ctx, cause)
	m.c.r.finishUsage(ctx, a.id, usagedomain.TokenUsage{}, &f)
	return m.start(ctx, a.cand, input, maxOutput)
}
