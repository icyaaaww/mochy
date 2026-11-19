package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// Engine is the storage engine of a deployment.
type Engine string

const (
	EnginePG     Engine = "pg"
	EngineSQLite Engine = "sqlite"
)

// EngineCaps are the engine capability bits.
type EngineCaps struct {
	MultiProcess      bool
	CrossProcessHints bool
}

// Caps returns the capabilities of e: PG is multi-process with cross-process
// Hints, SQLite is neither.
func (e Engine) Caps() EngineCaps {
	if e == EnginePG {
		return EngineCaps{MultiProcess: true, CrossProcessHints: true}
	}
	return EngineCaps{}
}

// EngineOf picks the engine from the DSN scheme only.
func EngineOf(dsn string) (Engine, error) {
	scheme, _, ok := strings.Cut(dsn, ":")
	if !ok {
		return "", fmt.Errorf("%w: no scheme in dsn", ErrUnknownEngine)
	}
	switch strings.ToLower(scheme) {
	case "postgres", "postgresql":
		return EnginePG, nil
	case "sqlite":
		return EngineSQLite, nil
	}
	return "", fmt.Errorf("%w: scheme %q", ErrUnknownEngine, scheme)
}

// RequireMultiProcess rejects an engine that cannot serve several processes;
// host calls it before Open for multi-instance forms.
func RequireMultiProcess(e Engine) error {
	if !e.Caps().MultiProcess {
		return fmt.Errorf("%w: %s", ErrEngineSingleProcess, e)
	}
	return nil
}

// IsolationID names an isolated instance: a PG schema, or isolates/<id>.db
// on SQLite. Lowercase only, so it maps to one schema and one file on
// case-insensitive file systems.
type IsolationID string

// tableName leaves room for the "_heads" suffix within PG's 63-byte limit.
var (
	tableName   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,56}$`)
	isolationID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
)

// Validate checks that id is safe as a schema name and a file name.
func (id IsolationID) Validate() error {
	if !isolationID.MatchString(string(id)) {
		return fmt.Errorf("%w: isolation id %q", ErrInvalidName, string(id))
	}
	return nil
}

// ValidTable checks that a log table name is safe to splice into SQL.
func ValidTable(name string) error {
	if !tableName.MatchString(name) {
		return fmt.Errorf("%w: table %q", ErrInvalidName, name)
	}
	return nil
}
