package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
	"github.com/mochyai/mochy/internal/store/query"
)

// Ports are what a provider supplies to Bootstrap.
type Ports struct {
	Engine    Engine
	Hints     HintBus
	Lock      MigrationLock
	Ledger    LedgerRepo
	Leases    LeaseRepo
	Processes ProcessRepo
	Logs      LogRepo
}

// Config bounds the DB. The provider parses it from the DSN with defaults.
type Config struct {
	// MaxTxDuration bounds every InTx and Read. It must stay under
	// LivenessTTL/3: a Tx holding SQLite's one writer delays renewal by up
	// to this much (D-storeseam-20, D-r2-12). WithDefaults makes zero
	// TTL/4.
	MaxTxDuration time.Duration
	// LivenessTTL is the liveness row's TTL: renewed every TTL/3, the
	// process stops itself after 2/3 TTL of failed renewals, and InTx
	// redoes for at most 2/3 TTL.
	LivenessTTL time.Duration
	// Boot prefixes every holder this DB registers, so a provider can tell
	// the rows of this boot from those of earlier ones (ExpireOtherBoots).
	Boot string
}

// DefaultLivenessTTL is the old system's work lease (D-r2-12).
const DefaultLivenessTTL = 45 * time.Second

// WithDefaults fills a zero MaxTxDuration from LivenessTTL, so a DSN that
// only shortens liveness_ttl keeps a valid Tx bound.
func (c Config) WithDefaults() Config {
	if c.MaxTxDuration == 0 {
		c.MaxTxDuration = c.LivenessTTL / 4
	}
	return c
}

func (c Config) validate() error {
	switch {
	case c.LivenessTTL <= 0:
		return errors.New("store/app: LivenessTTL must be positive")
	case c.MaxTxDuration <= 0:
		return errors.New("store/app: MaxTxDuration must be positive")
	case c.MaxTxDuration >= c.LivenessTTL/3:
		return fmt.Errorf("store/app: MaxTxDuration %v must be under LivenessTTL/3 (%v)", c.MaxTxDuration, c.LivenessTTL/3)
	}
	return nil
}

// Bootstrap migrates under the migration lock, then registers the
// process's liveness row and starts its renewal timer. The returned DB is
// fully migrated; the provider has started the Hint bus it passed in.
func Bootstrap(ctx context.Context, p Ports, migs []store.Migrations, cfg Config) (*DB, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	ahead, err := locked(ctx, p, migs)
	if err != nil {
		return nil, err
	}
	db := &DB{engine: p.Engine, bus: p.Hints, leases: p.Leases, logs: p.Logs, cfg: cfg, ahead: ahead}
	proc := newProcess(p.Engine, p.Processes, p.Hints, cfg, &db.metrics)
	if err := proc.start(ctx); err != nil {
		return nil, err
	}
	db.proc = proc
	return db, nil
}

func locked(ctx context.Context, p Ports, migs []store.Migrations) ([]domain.SchemaAhead, error) {
	unlock, err := p.Lock.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return migrate(ctx, p.Engine, p.Ledger, migs)
}

// migrate applies each component's pending migrations in order, each in its
// own Tx together with its ledger row, and returns the components whose
// ledger runs past this binary's catalog. The caller holds the migration
// lock.
func migrate(ctx context.Context, e Engine, ledger LedgerRepo, migs []store.Migrations) ([]domain.SchemaAhead, error) {
	if err := inEngineTx(ctx, e, ledger.Ensure); err != nil {
		return nil, fmt.Errorf("store: migration ledger: %w", err)
	}
	var ahead []domain.SchemaAhead
	for _, m := range migs {
		a, err := migrateComponent(ctx, e, ledger, m)
		if err != nil {
			return nil, err
		}
		if a != nil {
			ahead = append(ahead, *a)
		}
	}
	return ahead, nil
}

// migrateComponent applies m's pending migrations; a ledger past m's
// catalog applies none and is returned, logged as a warning.
func migrateComponent(ctx context.Context, e Engine, ledger LedgerRepo, m store.Migrations) (*domain.SchemaAhead, error) {
	known, err := domain.ParseMigrations(e.Engine(), m.FS(e.Engine()))
	if err != nil {
		return nil, fmt.Errorf("store: %s migrations: %w", m.Component, err)
	}
	var rows []domain.AppliedMigration
	err = inEngineTx(ctx, e, func(q query.Q) (err error) {
		rows, err = ledger.Applied(q, e.Engine(), m.Component)
		return err
	})
	if err != nil {
		return nil, err
	}
	l, err := domain.RestoreLedger(m.Component, known, rows)
	if err != nil {
		return nil, err
	}
	if a, ok := l.Ahead(); ok {
		slog.Warn("store: database schema is newer than this binary", "engine", e.Engine(), "component", a.Component,
			"applied", a.Applied, "known", a.Known)
		return &a, nil
	}
	for _, mig := range l.Pending() {
		err := inEngineTx(ctx, e, func(q query.Q) error {
			if _, err := q.Exec(mig.SQL); err != nil {
				return err
			}
			return ledger.Record(q, m.Component, mig)
		})
		if err != nil {
			return nil, fmt.Errorf("store: %s migration %d %s: %w", m.Component, mig.Version, mig.Name, err)
		}
		ev, err := l.Apply(mig)
		if err != nil {
			return nil, err
		}
		slog.Info("store: migration applied", "engine", ev.Engine, "component", ev.Component, "version", ev.Version)
	}
	return nil, nil
}

// inEngineTx runs one bootstrap step in a plain engine Tx: migrations are
// not bounded by MaxTxDuration and register no callbacks.
func inEngineTx(ctx context.Context, e Engine, fn func(query.Q) error) error {
	etx, err := e.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(etx); err != nil {
		_ = etx.Rollback()
		return err
	}
	return etx.Commit()
}
