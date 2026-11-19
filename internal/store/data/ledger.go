package data

import (
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
	"github.com/mochyai/mochy/internal/store/query"
)

// Ledger implements app.LedgerRepo on store_migrations, which lives inside
// the instance (a PG schema or a SQLite file) like every other table.
type Ledger struct{}

// Ensure creates the ledger table in portable DDL; it must exist before
// the store's own migrations, which it records.
func (Ledger) Ensure(q query.Q) error {
	_, err := q.Exec(`CREATE TABLE IF NOT EXISTS store_migrations (
		engine    TEXT NOT NULL,
		component TEXT NOT NULL,
		version   INTEGER NOT NULL,
		name      TEXT NOT NULL,
		checksum  TEXT NOT NULL,
		PRIMARY KEY (engine, component, version)
	)`)
	return err
}

func (Ledger) Applied(q query.Q, e store.Engine, component string) ([]domain.AppliedMigration, error) {
	rs, err := q.Query("SELECT version, checksum FROM store_migrations WHERE engine = ? AND component = ? ORDER BY version",
		string(e), component)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []domain.AppliedMigration
	for rs.Next() {
		var a domain.AppliedMigration
		if err := rs.Scan(&a.Version, &a.Checksum); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rs.Err()
}

func (Ledger) Record(tx query.Q, component string, m domain.Migration) error {
	_, err := tx.Exec("INSERT INTO store_migrations (engine, component, version, name, checksum) VALUES (?, ?, ?, ?, ?)",
		string(m.Engine), component, int64(m.Version), m.Name, m.Checksum)
	return err
}

//go:embed migrations
var migrationFiles embed.FS

// Component names the store's own migrations in the ledger.
const Component = "store"

// Migrations are the store's own tables: leases and the meta row.
// A provider runs them before the owners' migrations.
func Migrations() store.Migrations {
	return store.Migrations{Component: Component, PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded directory is fixed at build time
	}
	return f
}

// Repos are the four repositories of one engine.
type Repos struct {
	Leases    Leases
	Processes Processes
	Logs      Logs
	Ledger    Ledger
}

// NewRepos returns the repositories for engine e.
func NewRepos(e store.Engine) Repos {
	return Repos{Leases: Leases{e}, Processes: Processes{e}, Logs: Logs{e}}
}
