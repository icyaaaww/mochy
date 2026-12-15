package pg

import (
	"context"
	stdsql "database/sql"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/store/hintbus"
)

// OpenPoolExpiring opens dsn's pool of two connections that expire after d
// of lifetime and of idle time, for the pool expiry test.
func OpenPoolExpiring(dsn string, d time.Duration) (*stdsql.DB, error) {
	pc, _, err := parseDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, _ := openPool(pc, pool{maxOpen: 2, maxIdle: 2, lifetime: d, idleTime: d})
	return db, nil
}

// StartBus starts the bus of the instance dsn's search_path resolves to,
// on a pool of its own that Close closes too, for the bus contract test.
func StartBus(ctx context.Context, dsn string) (hintbus.Bus, error) {
	pc, cfg, err := parseDSN(dsn)
	if err != nil {
		return nil, err
	}
	pool, pc := openPool(pc, cfg.pool)
	id, err := instanceOf(ctx, pool)
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	b, err := startBus(ctx, pool, pc, hintChannel(id.schema), cfg.hintFlush)
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	return pooledBus{b, pool}, nil
}

type pooledBus struct {
	*bus
	pool *stdsql.DB
}

func (b pooledBus) Close() error { return errors.Join(b.bus.Close(), b.pool.Close()) }
