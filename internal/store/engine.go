package store

import (
	"io/fs"

	"github.com/mochyai/mochy/internal/store/domain"
)

// Engine is pg or sqlite.
type Engine = domain.Engine

const (
	EnginePG     = domain.EnginePG
	EngineSQLite = domain.EngineSQLite
)

// EngineCaps are the engine capability bits {MultiProcess, CrossProcessHints}.
type EngineCaps = domain.EngineCaps

// IsolationID names an isolated instance, such as a replay session id.
// The same id always names the same instance.
type IsolationID = domain.IsolationID

// EngineOf picks the engine from the DSN scheme only.
func EngineOf(dsn string) (Engine, error) { return domain.EngineOf(dsn) }

// RequireMultiProcess returns ErrEngineSingleProcess for an engine that
// cannot serve a multi-instance form; host calls it before Open.
func RequireMultiProcess(e Engine) error { return domain.RequireMultiProcess(e) }

// SchemaAhead is a component whose database ran past this binary's
// migrations (DB.SchemaAhead).
type SchemaAhead = domain.SchemaAhead

// Migrations are one component's forward-only migrations, one directory of
// NNNN_name.sql files per engine. Both directories hold the same versions.
type Migrations struct {
	Component  string
	PG, SQLite fs.FS
}

// FS returns the directory of engine e.
func (m Migrations) FS(e Engine) fs.FS {
	if e == EnginePG {
		return m.PG
	}
	return m.SQLite
}
