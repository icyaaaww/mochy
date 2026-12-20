package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/store"
)

// TxHolds is the Tx-bound hold and world-lookup surface returned by
// Lifecycle.Bind(tx) so higher-layer contexts (run, monitor) compose world
// holds atomically inside their own transactions without importing data.
type TxHolds struct {
	worlds   WorldsStore
	provider string
	tx       store.Tx
	clock    func() time.Time
}

// Bind returns a Tx-bound world/hold handle for tx.
func (l *Lifecycle) Bind(tx store.Tx) TxHolds {
	return TxHolds{
		worlds:   l.worlds,
		provider: l.plan.Provider,
		tx:       tx,
		clock:    l.clock.Now,
	}
}

// AcquireHoldIn acquires or refreshes hold on worldID inside the bound Tx,
// using the canonical environment_worlds -> environment_world_holds lock order.
func (h TxHolds) AcquireHoldIn(worldID string, hold domain.Hold) (domain.World, error) {
	return h.worlds.AcquireHoldIn(h.tx, worldID, hold, h.clock())
}

// ReleaseHoldIn releases holdKey matching attemptID on worldID inside the bound Tx.
func (h TxHolds) ReleaseHoldIn(worldID, holdKey, attemptID string) (bool, error) {
	return h.worlds.ReleaseHoldIn(h.tx, worldID, holdKey, attemptID, h.clock())
}

// ResolveWorldByKeyIn looks up the live world matching worldKey on the
// configured sandbox provider inside the bound Tx.
func (h TxHolds) ResolveWorldByKeyIn(worldKey string) (domain.World, error) {
	return h.worlds.GetByKeyIn(h.tx, h.provider, worldKey)
}

// GetWorldIn reads a world row by ID inside the bound Tx.
func (h TxHolds) GetWorldIn(worldID string) (domain.World, error) {
	return h.worlds.GetIn(h.tx, worldID)
}

// AcquireHold acquires a hold on worldID in its own transaction.
func (l *Lifecycle) AcquireHold(ctx context.Context, worldID string, hold domain.Hold) (domain.World, error) {
	if hold.Holder == "" && !hold.Kind.IsDurable() {
		hold.Holder = l.holderID()
	}
	return l.worlds.AcquireHold(ctx, worldID, hold, l.clock.Now())
}

// ReleaseHold releases a hold on worldID using context.WithoutCancel(ctx) so
// teardown after request/attempt cancellation reliably clears process holds.
func (l *Lifecycle) ReleaseHold(ctx context.Context, worldID, holdKey, attemptID string) (bool, error) {
	return l.worlds.ReleaseHold(context.WithoutCancel(ctx), worldID, holdKey, attemptID, l.clock.Now())
}

// TouchActive advances last_active_at monotonically for worldID.
func (l *Lifecycle) TouchActive(ctx context.Context, worldID string) error {
	return l.worlds.TouchActive(ctx, worldID, l.clock.Now())
}

// RunHoldSpec carries the lazy run-hold parameters passed downward via context
// from run/app so pure non-tool turns incur zero world-hold SQL while the first
// sandbox open in a run attempt acquires and pins the run hold.
type RunHoldSpec struct {
	HoldKey   string
	AttemptID string
	OnAcquire func(worldID string, release func())
}

type runHoldCtxKey struct{}

// WithRunHold attaches spec to ctx so ResolveWorld acquires a lazy run hold on
// the first sandbox open within the run attempt.
func WithRunHold(ctx context.Context, spec RunHoldSpec) context.Context {
	return context.WithValue(ctx, runHoldCtxKey{}, spec)
}

// RunHoldFrom extracts the RunHoldSpec from ctx if present.
func RunHoldFrom(ctx context.Context) (RunHoldSpec, bool) {
	spec, ok := ctx.Value(runHoldCtxKey{}).(RunHoldSpec)
	return spec, ok
}
