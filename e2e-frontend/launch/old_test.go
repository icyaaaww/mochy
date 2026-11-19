package launch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// oldSrc is the read-only old backend checkout, main 9fe5a2d: DIFFTEST_OLD_SRC,
// else the one next to this worktree.
func oldSrc() string {
	if v := os.Getenv("DIFFTEST_OLD_SRC"); v != "" {
		return v
	}
	return filepath.Join("..", "..", "..", "devops-backend-9fe5a2d-ro")
}

// missing skips a test whose input is not there, or fails it under
// DIFFTEST_REQUIRE_OLD=1 (CI): a gate that skips passes on nothing.
func missing(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("DIFFTEST_REQUIRE_OLD") == "1" {
		t.Fatalf(format+", and DIFFTEST_REQUIRE_OLD=1", args...)
	}
	t.Skipf(format, args...)
}

// A test whose input is missing skips for a developer and fails under
// DIFFTEST_REQUIRE_OLD=1, for the database and for the old checkout alike.
func TestMissingInputFailsWhenRequired(t *testing.T) {
	for _, tc := range []struct{ name, test, dsn string }{
		{"database", "TestCreateAndDropDB", ""},
		{"old checkout", "TestStartOld", "postgres://unused"},
	} {
		for _, require := range []string{"", "1"} {
			t.Run(tc.name+" require="+require, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^"+tc.test+"$", "-test.v")
				cmd.Env = append(os.Environ(), "TEST_DATABASE_DSN="+tc.dsn, "DIFFTEST_OLD_SRC="+t.TempDir()+"/none", "DIFFTEST_REQUIRE_OLD="+require)
				out, err := cmd.CombinedOutput()
				want := "--- SKIP: " + tc.test
				if require == "1" {
					want = "DIFFTEST_REQUIRE_OLD=1"
				}
				if failed := err != nil; failed != (require == "1") {
					t.Fatalf("child failed = %v (%v):\n%s", failed, err, out)
				}
				if !strings.Contains(string(out), want) {
					t.Errorf("child output lacks %q:\n%s", want, out)
				}
			})
		}
	}
}

func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.email=e@x", "-c", "user.name=e", "commit", "-qm", "c"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// A tracked change means the binary would not be the commit's: refused
// before anything is built.
func TestBuildOldRefusesADirtyCheckout(t *testing.T) {
	src := gitRepo(t, map[string]string{"go.mod": "module devops-backend\n"})
	if err := os.WriteFile(filepath.Join(src, "go.mod"), []byte("module changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	if _, err := BuildOld(context.Background(), src, cache); !errors.Is(err, ErrDirtyOldSource) {
		t.Fatalf("err = %v, want ErrDirtyOldSource", err)
	}
	if _, err := os.Stat(filepath.Join(cache, "old")); err == nil {
		t.Error("a dirty checkout left a build directory")
	}
}

// A binary already built for the commit is reused, not rebuilt.
func TestBuildOldReusesTheCommitsBinary(t *testing.T) {
	src := gitRepo(t, map[string]string{"go.mod": "module devops-backend\n"})
	sha, err := gitOut(src, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	bin := filepath.Join(cache, "old", sha, "server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("built"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := BuildOld(context.Background(), src, cache)
	if err != nil {
		t.Fatal(err)
	}
	if b.SHA != sha || b.Bin != bin {
		t.Errorf("got %+v, want sha %s bin %s", b, sha, bin)
	}
}

// With TEST_DATABASE_DSN set, the old server is built, started on a fresh
// database with the deploy block and answers health with its commit; the
// deploy channel is official, not one of the user's (/providers).
func TestStartOld(t *testing.T) {
	admin := os.Getenv("TEST_DATABASE_DSN")
	if admin == "" {
		missing(t, "TEST_DATABASE_DSN unset")
	}
	if _, err := os.Stat(oldSrc()); err != nil {
		missing(t, "no old checkout at %s (DIFFTEST_OLD_SRC)", oldSrc())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cache := filepath.Join(os.TempDir(), "e2efrontend-old-test") // kept: the build is slow
	b, err := BuildOld(ctx, oldSrc(), cache)
	if err != nil {
		t.Fatal(err)
	}
	db, err := CreateDB(ctx, admin, PGContainer)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Drop(context.Background())
	s, err := StartOld(ctx, b.Bin, t.TempDir(), "http://127.0.0.1:1/v1", db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	var health struct{ Version string }
	getJSON(t, s.URL()+"/api/health", &health)
	if health.Version != b.SHA {
		t.Errorf("health version %q, want %s", health.Version, b.SHA)
	}
	var official struct{ Channels []struct{ ID string } }
	getJSON(t, s.URL()+"/api/v1/providers/official", &official)
	if len(official.Channels) != 1 || official.Channels[0].ID != "managed:e2e" {
		t.Errorf("official channels %+v, want managed:e2e", official)
	}
	var own []struct{ ID string }
	getJSON(t, s.URL()+"/api/v1/providers", &own)
	for _, p := range own {
		if strings.HasSuffix(p.ID, "e2e") {
			t.Errorf("/providers lists the deploy channel: %+v", own)
		}
	}
}

func getJSON(t *testing.T, u string, v any) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", u, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
}
