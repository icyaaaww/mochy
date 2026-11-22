package sql

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// countingDB counts the statements run through Read.
type countingDB struct {
	store.DB
	n atomic.Int64
}

// countingQ is a snapshot whose query surface counts statements.
type countingQ struct {
	store.Snapshot
	query.Q
	n *atomic.Int64
}

func (c *countingDB) Read(ctx context.Context, fn func(ctx context.Context, s store.Snapshot) error) error {
	return c.DB.Read(ctx, func(ctx context.Context, rh store.Snapshot) error {
		return fn(ctx, countingQ{rh, query.Of(rh), &c.n})
	})
}

func (q countingQ) Exec(s string, args ...any) (query.Result, error) {
	q.n.Add(1)
	return q.Q.Exec(s, args...)
}

func (q countingQ) Query(s string, args ...any) (query.Rows, error) {
	q.n.Add(1)
	return q.Q.Query(s, args...)
}

func (q countingQ) QueryRow(s string, args ...any) query.Row {
	q.n.Add(1)
	return q.Q.QueryRow(s, args...)
}

func TestRouteReads(t *testing.T) {
	runMatrix(t, []repoCase{{"LoadStatements", routesLoadStatements}})
}

// Load reads the model with its bindings, the bound channels, and the
// order, the branch's chain, the manual switch and the owner's channel
// health in three statements, with every value intact.
func routesLoadStatements(t *testing.T, db store.DB) {
	alice := owner()
	scope := domain.OwnerScope(alice)
	a, b := newChannel(t, scope, "a"), newChannel(t, scope, "b")
	saveChannels(t, db, a, b)
	m := newModel(t, scope, "m")
	bindSaved(t, db, m, b, a)
	err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		for i, c := range []domain.ChannelID{a.ID(), b.ID()} {
			if _, err := query.Of(tx).Exec(`INSERT INTO model_channel_order (owner, channel_id, pos) VALUES (?, ?, ?)`,
				string(alice), string(c), i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	branch := kernel.BranchID(uid("br"))
	r := NewRoutes(db)
	st := domain.RouteState{Model: m.ID(), Run: "run_1", Channel: domain.ChannelRef{ID: b.ID(), Upstream: "up"}}
	if err := r.SaveRoute(t.Context(), alice, branch, st, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkFailed(t.Context(), alice, "ch|up", time.UnixMilli(1000)); err != nil {
		t.Fatal(err)
	}
	sticky := 900
	if _, err := NewSettings(db).UpdateRoutingPolicy(t.Context(), alice, func(cur domain.RoutingOverrides) (domain.RoutingOverrides, error) {
		return domain.MergeUserRoutingOverrides(cur, domain.RoutingOverrides{StickyTTLSec: &sticky})
	}); err != nil {
		t.Fatal(err)
	}

	c := &countingDB{DB: db}
	in, err := NewRoutes(c).Load(t.Context(), alice, m.ID(), branch)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if n := c.n.Load(); n > 3 {
		t.Errorf("Load ran %d statements, want at most 3", n)
	}
	if in.RoutingPolicy.StickyTTL != 15*time.Minute || in.RoutingPolicy.SlowTTFT != 20*time.Second || in.RoutingPolicy.FirstFrameTimeout != 120*time.Second {
		t.Errorf("routing policy %+v", in.RoutingPolicy)
	}
	bs := in.Model.Bindings()
	if len(bs) != 2 || bs[0].Channel != b.ID() || bs[1].Channel != a.ID() || bs[0].Upstream != "up" {
		t.Errorf("bindings %+v, want b then a", bs)
	}
	if len(in.Channels) != 2 || in.Channels[a.ID()] == nil || in.Channels[b.ID()] == nil {
		t.Errorf("channels %v", in.Channels)
	}
	if !slices.Equal(in.Order, []domain.ChannelID{a.ID(), b.ID()}) {
		t.Errorf("order %v", in.Order)
	}
	if in.Route == nil || in.Route.Channel.ID != b.ID() || in.Route.Run != "run_1" {
		t.Errorf("route %+v", in.Route)
	}
	if !in.Failures["ch|up"].Equal(time.UnixMilli(1000)) || in.Manual {
		t.Errorf("failures %v manual %v", in.Failures, in.Manual)
	}
	if in.Model.Name() != "m" || in.Model.ID() != m.ID() {
		t.Errorf("model %s %s", in.Model.ID(), in.Model.Name())
	}
}
