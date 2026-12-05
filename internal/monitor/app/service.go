package app

import (
	"context"
	"log/slog"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// KindFire is the work kind of a monitor's ticks: one live item per active
// monitor, keyed domain.WorkKey, its payload the monitor's id, due at the
// monitor's next_at.
const KindFire workdomain.KindName = "monitor.fire"

// Deps are what the monitor use cases run on.
type Deps struct {
	DB       store.DB
	Bind     Binder
	ReadBind ReadBinder
	// Work holds each monitor's monitor.fire item, written in the monitor's
	// own Txs.
	Work *workapp.Queue
	// Conv locks the user's conversation for the count and reads whether a
	// branch was deleted.
	Conv *convapp.Service
	// Activity is the list every monitor Tx folds its TaskChanged into.
	Activity actapp.Binder
	Notify   Notifier
	Roots    Roots
	Targets  Targets
	// Deferrer keeps the release of a check's process for when its offline
	// machine is back; the execenv Registry is one.
	Deferrer execenv.Deferrer
	Clock    kernel.Clock
	Log      *slog.Logger
}

// Service is the monitor use cases: Create, List and Stop for the tools
// and the panel, Fire for one tick of monitor.fire and Terminated for its
// Terminal hook.
type Service struct{ d Deps }

// New returns the monitor service on d.
func New(d Deps) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d}
}

// now is the clock's time as a monitor's columns keep it: UTC, whole
// milliseconds.
func (s *Service) now() time.Time { return s.d.Clock.Now().UTC().Truncate(time.Millisecond) }

// inTx runs fn in one Tx with the Tx's Listing, its list changes folded
// last.
func (s *Service) inTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx, l *actapp.Listing) error, opts ...store.TxOption) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		l := s.d.Activity.Begin(tx)
		if err := fn(ctx, tx, l); err != nil {
			return err
		}
		return l.Flush(ctx)
	}, opts...)
}

// read runs fn on the monitors table in a read snapshot of its own, which
// takes no write lock.
func (s *Service) read(ctx context.Context, fn func(r Reads) error) error {
	return s.d.DB.Read(ctx, func(_ context.Context, h store.Snapshot) error { return fn(s.d.ReadBind(h)) })
}

// workRef is the monitor's monitor.fire item.
func workRef(id domain.ID) workapp.ItemRef {
	return workapp.RefKey(KindFire, workdomain.DedupeKey(domain.WorkKey(id)))
}
