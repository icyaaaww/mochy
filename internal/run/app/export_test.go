package app

import (
	"context"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// The Tx writes run's use cases call, open to the tests outside the
// package that drive them on the real stores.

func Release(s Stores, ctx context.Context, p ReleasePlan) error { return s.release(ctx, p) }

func Wake(s Stores, ctx context.Context, e kernel.ExecID) error { return s.wake(ctx, e) }

func InboxIn(s Stores, l *actapp.Listing) inboxapp.Repos { return s.inbox(l) }

func ConvIn(s Stores, l *actapp.Listing) convapp.Repos { return s.conv(l) }

func QueueInput(s Stores, ctx context.Context, l *actapp.Listing, in inboxapp.NewItem) (inboxdomain.Item, bool, error) {
	return s.queueInput(ctx, l, in)
}

func AwaitingInput(s Stores, ctx context.Context, lease kernel.LeaseRef, exec kernel.ExecID, n int, tail string) error {
	return s.awaitingInput(ctx, lease, exec, n, tail)
}
