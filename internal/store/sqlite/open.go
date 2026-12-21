// Package sqlite is the SQLite store provider for the desktop and
// single-process forms. A state directory holds store.db, the isolated
// instances under isolates/ and the lock file that keeps a second process
// out of all of them.
package sqlite

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
	storedata "github.com/mochyai/mochy/internal/store/data"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

// config is parsed from the DSN query; every key has a default.
type config struct {
	app  app.Config
	busy time.Duration
	// newBus builds each instance's bus; nil is the in-process bus.
	newBus hintbus.New
	// wrap, set only by tests, wraps the engine (fault
	// injection at COMMIT).
	wrap func(app.Engine) app.Engine
}

var defaults = config{
	app:  app.Config{LivenessTTL: app.DefaultLivenessTTL},
	busy: 5 * time.Second,
}

// parseDSN reads sqlite:<dir>, sqlite://<dir> or file:<dir>, with optional
// max_tx, liveness_ttl and busy_timeout (Go durations).
func parseDSN(dsn string) (dir string, c config, err error) {
	scheme, rest, ok := strings.Cut(dsn, ":")
	if !ok || (scheme != "sqlite" && scheme != "file") {
		return "", c, fmt.Errorf("%w: %q is not a sqlite dsn", store.ErrUnknownEngine, dsn)
	}
	rest = strings.TrimPrefix(rest, "//")
	path, query, _ := strings.Cut(rest, "?")
	if path == "" {
		return "", c, errors.New("store/sqlite: dsn names no state directory")
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return "", c, fmt.Errorf("store/sqlite: dsn query: %w", err)
	}
	c = defaults
	for key, dst := range map[string]*time.Duration{
		"max_tx": &c.app.MaxTxDuration, "liveness_ttl": &c.app.LivenessTTL, "busy_timeout": &c.busy,
	} {
		if v := q.Get(key); v != "" {
			if *dst, err = time.ParseDuration(v); err != nil {
				return "", c, fmt.Errorf("store/sqlite: dsn %s: %w", key, err)
			}
		}
	}
	c.app = c.app.WithDefaults()
	return filepath.Clean(path), c, nil
}

func lockPath(dir string) string { return filepath.Join(dir, "store.lock") }

// Open locks the state directory, returning store.ErrLocked when another
// process holds it, and opens store.db migrated with the store's own
// migrations followed by migs. Holding the lock, it marks dead every
// liveness row of an earlier boot, so what a crashed process held is taken
// over at once (D-r2-10); its isolated instances do the same.
func Open(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
	return open(ctx, dsn, migs, nil, nil)
}

// OpenWith is Open whose instances, isolated ones included, each take
// their bus from newBus, nil being the provider's own; the instance's ID
// is its database file's path.
func OpenWith(newBus hintbus.New) func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
	return OpenWrapped(newBus, nil)
}

// OpenWrapped is OpenWith whose instances' engines wrap wraps, when set;
// only tests set it, to inject faults at COMMIT (storetest.CommitFault).
func OpenWrapped(newBus hintbus.New, wrap func(app.Engine) app.Engine) func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
	return func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
		return open(ctx, dsn, migs, newBus, wrap)
	}
}

func open(ctx context.Context, dsn string, migs []store.Migrations, newBus hintbus.New, wrap func(app.Engine) app.Engine) (store.DB, error) {
	dir, cfg, err := parseDSN(dsn)
	if err != nil {
		return nil, err
	}
	cfg.newBus, cfg.wrap = newBus, wrap
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	cfg.app.Boot = newBoot()
	db, err := openInstance(ctx, filepath.Join(dir, "store.db"), cfg, migs)
	if err != nil {
		_ = unlock()
		return nil, err
	}
	db.dir, db.unlock = dir, unlock
	return db, nil
}

func openInstance(ctx context.Context, path string, cfg config, migs []store.Migrations) (*DB, error) {
	raw, err := openEngine(path, cfg.busy)
	if err != nil {
		return nil, err
	}
	var eng app.Engine = raw
	if cfg.wrap != nil {
		eng = cfg.wrap(eng)
	}
	b, err := instanceBus(ctx, cfg, path)
	if err != nil {
		return nil, errors.Join(err, eng.Close())
	}
	r := storedata.NewRepos(store.EngineSQLite)
	all := append([]store.Migrations{storedata.Migrations()}, migs...)
	inner, err := app.Bootstrap(ctx, app.Ports{
		Engine: eng, Hints: b, Lock: noLock{}, Ledger: r.Ledger, Leases: r.Leases, Processes: r.Processes, Logs: r.Logs,
	}, all, cfg.app)
	if err != nil {
		return nil, errors.Join(err, b.Close(), eng.Close())
	}
	if err := inner.ExpireOtherBoots(ctx); err != nil {
		return nil, errors.Join(err, inner.Close())
	}
	return &DB{DB: inner, raw: raw, cfg: cfg, migs: migs, children: map[*DB]struct{}{}}, nil
}

// instanceBus is the bus of the instance at path: cfg.newBus's, else the
// in-process bus.
func instanceBus(ctx context.Context, cfg config, path string) (hintbus.Bus, error) {
	builtin := func(context.Context) (hintbus.Bus, error) { return newBus(), nil }
	if cfg.newBus == nil {
		return builtin(ctx)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return cfg.newBus(ctx, hintbus.Instance{ID: abs, Builtin: builtin})
}

// newBoot names one Open of the state directory; every holder registered
// under it starts with it.
func newBoot() string {
	return "b" + kernel.RandomHex(6) + "."
}

// noLock: the state-directory lock already keeps every other process out,
// and Bootstrap runs once per instance.
type noLock struct{}

func (noLock) Lock(context.Context) (func(), error) { return func() {}, nil }

// DB is a SQLite instance: the state directory's store.db, or an isolated
// instance under isolates/.
type DB struct {
	*app.DB
	raw      *engine
	cfg      config
	migs     []store.Migrations
	parent   *DB          // set on an isolated instance only
	dir      string       // set on the parent only
	unlock   func() error // releases the state-directory lock; parent only
	mu       sync.Mutex
	children map[*DB]struct{}
	once     sync.Once
	closeErr error
}

func (d *DB) isolated() bool { return d.parent != nil }

// PoolStats snapshots the SQLite write and read connection pool statistics.
func (d *DB) PoolStats() []obs.PoolStat {
	if d == nil {
		return nil
	}
	return d.raw.poolStats()
}

// Close closes the open isolated instances first: they rely on the
// parent's directory lock. It is safe to call more than once.
func (d *DB) Close() error {
	d.once.Do(func() {
		d.mu.Lock()
		kids := d.children
		d.children = map[*DB]struct{}{}
		d.mu.Unlock()
		var errs []error
		for c := range kids {
			errs = append(errs, c.Close())
		}
		errs = append(errs, d.DB.Close())
		if d.unlock != nil {
			errs = append(errs, d.unlock())
		}
		d.closeErr = errors.Join(errs...)
		if d.parent != nil {
			d.parent.forget(d)
		}
	})
	return d.closeErr
}
