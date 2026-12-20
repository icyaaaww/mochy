package app

import (
	"context"
	"log/slog"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Deps are what the monitor use cases run on.
type Deps struct {
	DB       store.DB
	Bind     Binder
	ReadBind ReadBinder
	// Work holds each monitor's item, monitor.fire or monitor.stream by
	// its source, written in the monitor's own Txs.
	Work *workapp.Queue
	// Conv locks the user's conversation for the count and reads whether a
	// branch was deleted.
	Conv *convapp.Service
	// Inbox tells a stream whether its last notice still waits unclaimed.
	Inbox *inboxapp.Service
	// Activity is the list every monitor Tx folds its TaskChanged into.
	Activity actapp.Binder
	Notify   Notifier
	Roots    Roots
	Targets  Targets
	// Zones is the user's time zone a cron rule runs in when the call names
	// none.
	Zones Zones
	// Deferrer keeps the release of a check's process for when its offline
	// machine or sleeping sandbox is back; the execenv Registry is one.
	Deferrer execenv.Deferrer
	// WorldHolds binds durable monitor_stream / monitor_clock holds to monitor Txs.
	WorldHolds func(store.Tx) envapp.TxHolds
	// EnvBranches reads branch boundaries for MonitorOutput caller-branch authz.
	EnvBranches envapp.BranchEnvRepo
	// ListUnpinned and BackfillRow self-backfill legacy monitors.world_id on startup.
	ListUnpinned func(store.Snapshot) ([]domain.Monitor, error)
	BackfillRow  func(store.Tx, domain.ID, string, string) (bool, error)
	Clock        kernel.Clock
	Log          *slog.Logger
}

// Service is the monitor use cases: Create, List and Stop for the tools
// and the panel, Output for MonitorOutput, Fire for one tick of
// monitor.fire, Stream for one attempt of monitor.stream, and Terminated
// for their Terminal hook.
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

// workRef is the monitor's work item, of its source's kind.
func workRef(m domain.Monitor) workapp.ItemRef {
	return workapp.RefKey(m.Source().WorkKind(), workdomain.DedupeKey(domain.WorkKey(m.ID)))
}
