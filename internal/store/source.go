package store

import "context"

// Source is a read-only handle on a database another program owns: a
// copy of the old system's database being imported. Opening one runs no
// migration and writes nothing, no liveness row, no lock, no Hint; every
// Read is one consistent read-only snapshot bounded like DB.Read.
type Source interface {
	Read(ctx context.Context, fn func(ctx context.Context, s Snapshot) error) error
	Engine() Engine
	Close() error
}
