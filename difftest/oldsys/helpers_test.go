package oldsys

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// DBName is the path's database, whatever the query and credentials.
func TestDBName(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://test:test@127.0.0.1:55460/mochy?sslmode=disable": "mochy",
		"postgres://test:test@127.0.0.1:55460/difftest_new_ab":       "difftest_new_ab",
		"://bad": "",
	} {
		if got := DBName(dsn); got != want {
			t.Errorf("DBName(%q) = %q, want %q", dsn, got, want)
		}
	}
}

// The goroutine count is the total on the profile's first line.
func TestGoroutinesReadsProfileTotal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/debug/pprof/goroutine" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("goroutine profile: total 7\n1 @ 0x123\n"))
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	got, err := Goroutines(addr)
	if err != nil {
		t.Fatal(err)
	}
	if got != 7 {
		t.Fatalf("Goroutines = %d, want 7", got)
	}
	if _, err := Goroutines(""); err == nil {
		t.Fatal("an empty pprof address did not fail")
	}
}

// The admin DSN is the env's, the default when unset, and the shared server
// is refused.
func TestAdminDSNFromEnv(t *testing.T) {
	t.Setenv("DIFFTEST_PG_ADMIN_DSN", "")
	got, err := AdminDSNFromEnv()
	if err != nil || got != DefaultAdminDSN {
		t.Fatalf("unset: %q, %v", got, err)
	}
	t.Setenv("DIFFTEST_PG_ADMIN_DSN", "postgres://u:p@127.0.0.1:55449/x?sslmode=disable")
	if _, err := AdminDSNFromEnv(); !errors.Is(err, ErrSharedServer) {
		t.Fatalf("shared server: %v", err)
	}
	t.Setenv("DIFFTEST_PG_ADMIN_DSN", "postgres://u:p@127.0.0.1:55555/x?sslmode=disable")
	if got, err := AdminDSNFromEnv(); err != nil || got != "postgres://u:p@127.0.0.1:55555/x?sslmode=disable" {
		t.Fatalf("explicit: %q, %v", got, err)
	}
}
