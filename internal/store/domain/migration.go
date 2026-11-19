package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Migration is one entry of an engine's migration directory. Its file is
// named NNNN_name.sql; Version is the leading number.
type Migration struct {
	Engine   Engine
	Version  int
	Name     string
	Checksum string
	SQL      string
}

// AppliedMigration is one ledger row.
type AppliedMigration struct {
	Version  int
	Checksum string
}

// MigrationApplied is logged after a migration commits.
type MigrationApplied struct {
	Engine    Engine
	Component string
	Version   int
}

// ParseMigrations reads the *.sql files at the root of fsys, ordered by
// version. Versions must run 1, 2, 3... without gaps or repeats.
func ParseMigrations(e Engine, fsys fs.FS) ([]Migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	ms := make([]Migration, 0, len(names))
	for _, n := range names {
		m, err := parseMigration(e, fsys, n)
		if err != nil {
			return nil, err
		}
		ms = append(ms, m)
	}
	slices.SortFunc(ms, func(a, b Migration) int { return a.Version - b.Version })
	for i, m := range ms {
		if m.Version != i+1 {
			return nil, fmt.Errorf("%w: %s version %d at position %d", ErrMigrationGap, e, m.Version, i+1)
		}
	}
	return ms, nil
}

func parseMigration(e Engine, fsys fs.FS, file string) (Migration, error) {
	base := strings.TrimSuffix(path.Base(file), ".sql")
	num, name, _ := strings.Cut(base, "_")
	v, err := strconv.Atoi(num)
	if err != nil || v < 1 {
		return Migration{}, fmt.Errorf("%w: file %q has no version prefix", ErrMigrationGap, file)
	}
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return Migration{}, err
	}
	sum := sha256.Sum256(b)
	return Migration{Engine: e, Version: v, Name: name, Checksum: hex.EncodeToString(sum[:]), SQL: string(b)}, nil
}

// MigrationLedger is the applied state of one component on one engine.
// Applied versions are a contiguous prefix of the known catalog, or run
// past it: a newer binary migrated first, as before a rollback. Such a
// ledger restores and is reported (Ahead), not refused: the previous
// release must serve the newer database as long as its migrations only
// expand, which the rollback check proves per release; whether they did
// is not something this binary can read off the ledger.
type MigrationLedger struct {
	component string
	known     []Migration
	applied   int // number of known migrations applied
	top       int // highest applied version
}

// SchemaAhead is a component whose database holds migrations this binary
// does not know: Applied is the highest applied version, Known the
// highest this binary has.
type SchemaAhead struct {
	Component string `json:"component"`
	Applied   int    `json:"applied"`
	Known     int    `json:"known"`
}

// RestoreLedger checks the ledger rows against the known catalog: rows must
// be 1..n without gaps and every known version's checksum must match.
func RestoreLedger(component string, known []Migration, applied []AppliedMigration) (*MigrationLedger, error) {
	for i, m := range known {
		if m.Version != i+1 {
			return nil, fmt.Errorf("%w: %s catalog version %d at position %d", ErrMigrationGap, component, m.Version, i+1)
		}
	}
	rows := slices.Clone(applied)
	slices.SortFunc(rows, func(a, b AppliedMigration) int { return a.Version - b.Version })
	n := 0
	for i, a := range rows {
		if a.Version != i+1 {
			return nil, fmt.Errorf("%w: %s applied version %d at position %d", ErrMigrationGap, component, a.Version, i+1)
		}
		if i < len(known) {
			if a.Checksum != known[i].Checksum {
				return nil, fmt.Errorf("%w: %s version %d", ErrMigrationChecksum, component, a.Version)
			}
			n++
		}
	}
	return &MigrationLedger{component: component, known: known, applied: n, top: len(rows)}, nil
}

// Ahead reports the ledger's versions above the catalog; ok is false when
// it has none.
func (l *MigrationLedger) Ahead() (SchemaAhead, bool) {
	if l.top <= len(l.known) {
		return SchemaAhead{}, false
	}
	return SchemaAhead{Component: l.component, Applied: l.top, Known: len(l.known)}, true
}

// Pending returns the known migrations not yet applied, in order.
func (l *MigrationLedger) Pending() []Migration { return l.known[l.applied:] }

// Apply records m as applied; m must be the next pending migration.
func (l *MigrationLedger) Apply(m Migration) (MigrationApplied, error) {
	if l.applied == len(l.known) || l.known[l.applied].Version != m.Version {
		return MigrationApplied{}, fmt.Errorf("%w: %s version %d is not next", ErrMigrationGap, l.component, m.Version)
	}
	if l.known[l.applied].Checksum != m.Checksum {
		return MigrationApplied{}, fmt.Errorf("%w: %s version %d", ErrMigrationChecksum, l.component, m.Version)
	}
	l.applied++
	return MigrationApplied{Engine: m.Engine, Component: l.component, Version: m.Version}, nil
}
