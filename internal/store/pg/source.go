package pg

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
)

// sourceMaxTx bounds one Read of a Source unless the DSN's max_tx says
// otherwise: no liveness row is renewed behind it, and a read of a large
// old table takes longer than a store Tx may.
const sourceMaxTx = 5 * time.Minute

// OpenSource opens the database dsn names read-only: no migration, no
// liveness row, no lock and no listener, so it can be pointed at a
// database another program owns.
func OpenSource(ctx context.Context, dsn string) (store.Source, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, err
	}
	if !u.Query().Has("max_tx") {
		q := u.Query()
		q.Set("max_tx", sourceMaxTx.String())
		u.RawQuery = q.Encode()
	}
	pc, cfg, err := parseDSN(u.String())
	if err != nil {
		return nil, err
	}
	pool, _ := openPool(pc, cfg.pool)
	if err := pool.PingContext(ctx); err != nil {
		return nil, errors.Join(classify(err), pool.Close())
	}
	return app.NewSource(engine{pool}, cfg.app.MaxTxDuration), nil
}
