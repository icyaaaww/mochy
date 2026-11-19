package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
)

// stopLoss is a bus whose cross-process StopTopics never arrive: a peer
// that commits a stop and dies before its Hint is sent.
type stopLoss struct{ hintbus.Bus }

func (b stopLoss) Publish(hs []store.Hint) {
	kept := make([]store.Hint, 0, len(hs))
	for _, h := range hs {
		if h.Topic != app.StopTopic {
			kept = append(kept, h)
		}
	}
	b.Bus.Publish(kept)
}

func stopLossBus() hintbus.New {
	return func(ctx context.Context, in hintbus.Instance) (hintbus.Bus, error) {
		inner, err := in.Builtin(ctx)
		if err != nil {
			return nil, err
		}
		return stopLoss{inner}, nil
	}
}

// TestStopReachesHolderAfterPeerExpiry (S12): a peer commits a stop and
// dies before its Hint is sent. The holder's StopWatch learns that the peer is
// gone from its own liveness renewal's Resync, rereads the stopping row,
// and stops the attempt, without ever seeing the lost Hint.
func TestStopReachesHolderAfterPeerExpiry(t *testing.T) {
	// A short TTL keeps the wait bounded, but every Tx deadline follows it
	// (TTL/4 by default); 2s leaves enough of a deadline under -race on a
	// loaded host.
	const ttl = 2 * time.Second
	matrix.Reopen(t, []store.Migrations{executiondata.Migrations()}, "liveness_ttl="+ttl.String(), func(t *testing.T, open func(*testing.T) store.DB) {
		dbPeer := open(t) // registers first, so the holder sees it as a peer
		if dbPeer.Engine() != store.EnginePG {
			t.Skip("PG only: two processes share one store instance")
		}
		dbHolder := open(t)
		peer, holder := newEnv(t, dbPeer), newEnv(t, dbHolder)
		id, lease := startRoot(t, holder, domain.KindTool, "")
		// The attempt Holds the exec key; registering it here keeps the
		// renewal from letting the key go (and Resyncing) before the peer
		// expires.
		_, releaseKey := holder.db.Process().Hold(bg, kernel.ExecFenceKey(id))
		defer releaseKey()
		att, err := holder.svc.OpenAttempt(bg, id, *lease, 0, false, nil)
		must(t, "open", err)
		must(t, "emit", holder.svc.Emit(att, 1, payloads("x")))
		must(t, "flush", holder.st.Batcher().Flush(bg))

		ctx, cancel := context.WithCancel(bg)
		defer cancel()
		holder.svc.StopWatch().Start(ctx)
		attemptCtx, release := holder.svc.Watch(ctx, id, "o1")
		defer release()

		start := time.Now()
		_, err = peer.svc.Cancel(bg, app.CancelCmd{Owner: "o1", ID: id, Reason: domain.UserStop})
		must(t, "peer stop", err)
		// The peer dies before its Hint is sent; its liveness row expires
		// TTL later.
		if err := dbPeer.Close(); err != nil {
			t.Fatal(err)
		}

		testkit.Eventually(t, "the stop to reach the holder after the peer's expiry", testkit.Patience, func() bool {
			return attemptCtx.Err() != nil
		})
		if err := context.Cause(attemptCtx); !errors.Is(err, domain.ErrStopped) ||
			err.Error() != domain.Stopped(domain.StopUser).Error() {
			t.Fatalf("cause %v, want a user stop", err)
		}
		if took := time.Since(start); took < ttl*2/3 {
			t.Fatalf("the stop arrived after %v, before the peer's row could expire: the Hint was not lost", took)
		}
	}, matrix.HintBus(stopLossBus()))
}
