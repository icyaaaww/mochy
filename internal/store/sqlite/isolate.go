package sqlite

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mochyai/mochy/internal/store"
)

func (d *DB) isolatePath(id store.IsolationID) string {
	return filepath.Join(d.dir, "isolates", string(id)+".db")
}

// Isolate opens or creates isolates/<id>.db with its own bus. The parent's
// directory lock covers it, so the same id reattaches after any restart.
// cleanup closes it and removes the file with its WAL and SHM files.
func (d *DB) Isolate(ctx context.Context, id store.IsolationID) (store.DB, func(), error) {
	if d.isolated() {
		return nil, nil, store.ErrNestedIsolation
	}
	if err := id.Validate(); err != nil {
		return nil, nil, err
	}
	path := d.isolatePath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	iso, err := openInstance(ctx, path, d.cfg, d.migs)
	if err != nil {
		return nil, nil, err
	}
	iso.parent = d
	d.mu.Lock()
	d.children[iso] = struct{}{}
	d.mu.Unlock()
	return iso, func() { cleanup(iso, path) }, nil
}

func (d *DB) forget(c *DB) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.children, c)
}

func cleanup(iso *DB, path string) {
	errs := []error{iso.Close()}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		slog.Warn("store/sqlite: isolate cleanup", "path", path, "err", err)
	}
}
