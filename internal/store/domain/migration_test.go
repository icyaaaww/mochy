package domain

import (
	"errors"
	"testing"
	"testing/fstest"
)

func catalog(t *testing.T, files ...string) []Migration {
	t.Helper()
	fsys := fstest.MapFS{}
	for _, f := range files {
		fsys[f] = &fstest.MapFile{Data: []byte("-- " + f)}
	}
	ms, err := ParseMigrations(EnginePG, fsys)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func TestParseMigrations(t *testing.T) {
	ms := catalog(t, "0002_b.sql", "0001_a.sql", "README.md")
	if len(ms) != 2 || ms[0].Version != 1 || ms[0].Name != "a" || ms[1].Version != 2 {
		t.Fatalf("migrations = %+v", ms)
	}
	if ms[0].Checksum == "" || ms[0].Checksum == ms[1].Checksum || ms[0].SQL != "-- 0001_a.sql" {
		t.Fatalf("checksum/sql = %+v", ms[0])
	}
	bad := map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {}, "0003_c.sql": {}},
		"repeat":    {"0001_a.sql": {}, "1_b.sql": {}},
		"no number": {"init.sql": {}},
		"zero":      {"0000_a.sql": {}},
	}
	for name, fsys := range bad {
		if _, err := ParseMigrations(EnginePG, fsys); !errors.Is(err, ErrMigrationGap) {
			t.Errorf("%s: err = %v, want ErrMigrationGap", name, err)
		}
	}
}

func applied(ms []Migration, n int) []AppliedMigration {
	out := make([]AppliedMigration, n)
	for i := range out {
		out[i] = AppliedMigration{Version: i + 1, Checksum: ms[i].Checksum}
	}
	return out
}

func TestRestoreLedger(t *testing.T) {
	ms := catalog(t, "0001_a.sql", "0002_b.sql", "0003_c.sql")
	unknownHigh := append(applied(ms, 3), AppliedMigration{Version: 4, Checksum: "x"})
	changed := applied(ms, 2)
	changed[1].Checksum = "x"
	cases := []struct {
		name        string
		applied     []AppliedMigration
		wantErr     error
		wantPending int
	}{
		{"fresh", nil, nil, 3},
		{"prefix", applied(ms, 2), nil, 1},
		{"all", applied(ms, 3), nil, 0},
		{"unknown higher version tolerated", unknownHigh, nil, 0},
		{"gap", []AppliedMigration{applied(ms, 1)[0], {Version: 3, Checksum: ms[2].Checksum}}, ErrMigrationGap, 0},
		{"checksum changed", changed, ErrMigrationChecksum, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, err := RestoreLedger("ctx", ms, c.applied)
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if err == nil && len(l.Pending()) != c.wantPending {
				t.Fatalf("pending = %d, want %d", len(l.Pending()), c.wantPending)
			}
		})
	}
}

// A ledger past the catalog restores, applies nothing and reports how far
// it runs ahead; one within the catalog reports nothing.
func TestLedgerAhead(t *testing.T) {
	ms := catalog(t, "0001_a.sql", "0002_b.sql")
	for _, c := range []struct {
		name    string
		applied []AppliedMigration
		want    SchemaAhead
		ahead   bool
	}{
		{"behind", applied(ms, 1), SchemaAhead{}, false},
		{"level", applied(ms, 2), SchemaAhead{}, false},
		{"ahead", append(applied(ms, 2), AppliedMigration{Version: 3, Checksum: "x"}, AppliedMigration{Version: 4, Checksum: "y"}),
			SchemaAhead{Component: "ctx", Applied: 4, Known: 2}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, err := RestoreLedger("ctx", ms, c.applied)
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := l.Ahead(); ok != c.ahead || got != c.want {
				t.Fatalf("Ahead = %+v, %v; want %+v, %v", got, ok, c.want, c.ahead)
			}
		})
	}
}

func TestLedgerApply(t *testing.T) {
	ms := catalog(t, "0001_a.sql", "0002_b.sql")
	l, err := RestoreLedger("ctx", ms, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Apply(ms[1]); !errors.Is(err, ErrMigrationGap) {
		t.Fatalf("out of order: err = %v", err)
	}
	tampered := ms[0]
	tampered.Checksum = "x"
	if _, err := l.Apply(tampered); !errors.Is(err, ErrMigrationChecksum) {
		t.Fatalf("tampered: err = %v", err)
	}
	for _, m := range ms {
		ev, err := l.Apply(m)
		want := MigrationApplied{Engine: EnginePG, Component: "ctx", Version: m.Version}
		if err != nil || ev != want {
			t.Fatalf("apply %d: %+v, %v", m.Version, ev, err)
		}
	}
	if len(l.Pending()) != 0 {
		t.Fatal("pending after applying all")
	}
	if _, err := l.Apply(ms[0]); !errors.Is(err, ErrMigrationGap) {
		t.Fatalf("reapply: err = %v", err)
	}
}
