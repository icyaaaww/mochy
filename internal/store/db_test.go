package store

import (
	"testing"
	"testing/fstest"
)

func TestMigrationsFS(t *testing.T) {
	pg, sq := fstest.MapFS{"0001_a.sql": {}}, fstest.MapFS{}
	m := Migrations{Component: "c", PG: pg, SQLite: sq}
	if _, ok := m.FS(EnginePG).(fstest.MapFS)["0001_a.sql"]; !ok {
		t.Error("pg dir")
	}
	if len(m.FS(EngineSQLite).(fstest.MapFS)) != 0 {
		t.Error("sqlite dir")
	}
}
