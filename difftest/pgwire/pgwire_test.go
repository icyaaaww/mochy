package pgwire

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestKind(t *testing.T) {
	tests := map[string]stmtKind{
		"begin isolation level read committed": begin,
		"BEGIN READ ONLY":                      begin,
		"start transaction":                    begin,
		"commit":                               control,
		"ROLLBACK":                             control,
		"savepoint s1":                         control,
		"release savepoint s1":                 control,
		"-- ping":                              empty,
		"":                                     empty,
		";":                                    empty,
		"/* c */ select 1":                     plain,
		"-- note\nUPDATE t SET a = 1":          plain,
		"(SELECT 1) UNION (SELECT 2)":          plain,
		"WITH x AS (SELECT 1) SELECT * FROM x": plain,
		"INSERT INTO t VALUES ($1) ON CONFLICT DO NOTHING":  plain,
		"select pg_notify('c', 'p')":                        plain,
		"  \n\tdelete from t where id = $1 returning id  ;": plain,
	}
	for q, want := range tests {
		if got := kind(q); got != want {
			t.Errorf("kind(%q) = %d, want %d", q, got, want)
		}
	}
}

func TestSub(t *testing.T) {
	a := Counts{Statements: 10, Transactions: 3, RoundTrips: 20, Connections: 2, ByQuery: map[string]int64{"x": 7, "y": 3}}
	b := Counts{Statements: 4, Transactions: 1, RoundTrips: 8, Connections: 2, ByQuery: map[string]int64{"x": 4}}
	d := a.Sub(b)
	if d.Statements != 6 || d.Transactions != 2 || d.RoundTrips != 12 || d.Connections != 0 {
		t.Fatalf("%+v", d)
	}
	if len(d.ByQuery) != 2 || d.ByQuery["x"] != 3 || d.ByQuery["y"] != 3 {
		t.Fatalf("by query %v", d.ByQuery)
	}
}

// A real client through the proxy: the answers come back unchanged, and
// each statement, transaction and wait for the server is counted once.
func TestCountsThroughProxy(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the test PostgreSQL")
	}
	dsn := os.Getenv("DIFFTEST_PG_ADMIN_DSN")
	if dsn == "" {
		dsn = "postgres://test:test@127.0.0.1:55460/mochy?sslmode=disable"
	}
	target, err := Target(dsn)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Listen(target)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	via, err := p.Via(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, via)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	start := p.Counts()

	if _, err := conn.Exec(ctx, "begin"); err != nil { // simple protocol: 1 wait
		t.Fatal(err)
	}
	for i := range 2 { // a new statement: prepare, then run (2 waits); cached: run (1)
		var got int
		if err := conn.QueryRow(ctx, "select $1::int + 1", i).Scan(&got); err != nil || got != i+1 {
			t.Fatalf("select: %d, %v", got, err)
		}
	}
	if _, err := conn.Exec(ctx, "commit"); err != nil { // 1 wait
		t.Fatal(err)
	}
	if err := conn.Ping(ctx); err != nil { // an empty query: 1 wait, no statement
		t.Fatal(err)
	}
	d := p.Counts().Sub(start)
	if d.Statements != 2 || d.Transactions != 1 || d.RoundTrips != 6 {
		t.Errorf("statements %d (want 2), transactions %d (want 1), round trips %d (want 6)", d.Statements, d.Transactions, d.RoundTrips)
	}
	if n := d.ByQuery["select $1::int + 1"]; n != 2 || len(d.ByQuery) != 1 {
		t.Errorf("by query %v", d.ByQuery)
	}
	if c := p.Counts(); c.Connections != 1 || c.Uncounted != 0 {
		t.Errorf("connections %d, uncounted %d", c.Connections, c.Uncounted)
	}
}
