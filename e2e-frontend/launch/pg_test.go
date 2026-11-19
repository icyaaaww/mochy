package launch

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mochyai/difftest/fakeup"
)

func TestCreateDBRefuses(t *testing.T) {
	tests := []struct {
		name, dsn string
		want      error
	}{
		{"shared server", "postgres://test:test@127.0.0.1:55449/mochy?sslmode=disable", ErrSharedServer},
		{"no host", "postgres:///mochy", nil},
		{"no user", "postgres://127.0.0.1:55460/mochy", nil},
		{"unparsable", "postgres://%zz", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, err := CreateDB(context.Background(), tc.dsn, "no-such-container")
			if err == nil {
				t.Fatalf("CreateDB accepted %q (%s)", tc.dsn, db.Name)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// With TEST_DATABASE_DSN set, a database is created on the test server
// and dropped again.
func TestCreateAndDropDB(t *testing.T) {
	admin := os.Getenv("TEST_DATABASE_DSN")
	if admin == "" {
		missing(t, "TEST_DATABASE_DSN unset")
	}
	ctx := context.Background()
	db, err := CreateDB(ctx, admin, PGContainer)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(db.Name, "mochy_e2e_") || !strings.Contains(db.DSN, "/"+db.Name+"?") {
		t.Errorf("name %q dsn %q", db.Name, db.DSN)
	}
	if err := db.exec(ctx, `SELECT 1 FROM pg_database WHERE datname = '`+db.Name+`'`); err != nil {
		t.Errorf("database not visible: %v", err)
	}
	if err := db.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	// Dropping twice is not an error (IF EXISTS), so a cleanup may repeat.
	if err := db.Drop(ctx); err != nil {
		t.Errorf("second drop: %v", err)
	}
}

// Without a cluster the instance endpoints answer 404.
func TestControlWithoutCluster(t *testing.T) {
	up, err := fakeup.Start(Model)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	c, err := StartControl(up, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := post(t, c.URL()+"/signal", `{"instance":"i1","signal":"KILL"}`); got != 404 {
		t.Errorf("signal: %d, want 404", got)
	}
	if got := post(t, c.URL()+"/restart", `{"instance":"i1"}`); got != 404 {
		t.Errorf("restart: %d, want 404", got)
	}
}
