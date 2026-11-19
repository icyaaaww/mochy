package matrix

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const adminDSNChildEnv = "MATRIX_ADMIN_DSN_CHILD"

// TestAdminDSN: without a DSN the PG side skips, and fails instead when
// MOCHY_REQUIRE_PG=1; with a DSN it is returned either way. Skip and
// failure end the test, so each no-DSN case runs in a child process.
func TestAdminDSN(t *testing.T) {
	if os.Getenv(adminDSNChildEnv) == "1" {
		AdminDSN(t)
		t.Log("AdminDSN returned")
		return
	}
	for _, tc := range []struct {
		name    string
		require string
		ok      bool
		want    string
	}{
		{"unset skips", "", true, "--- SKIP: TestAdminDSN"},
		{"not 1 skips", "0", true, "--- SKIP: TestAdminDSN"},
		{"required fails", "1", false, "TEST_DATABASE_DSN is not set and MOCHY_REQUIRE_PG=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestAdminDSN$", "-test.v")
			cmd.Env = append(withoutEnv(os.Environ(), DSNEnv, RequirePGEnv), adminDSNChildEnv+"=1")
			if tc.require != "" {
				cmd.Env = append(cmd.Env, RequirePGEnv+"="+tc.require)
			}
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatalf("child err = %v, want ok=%v\n%s", err, tc.ok, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Fatalf("child output lacks %q\n%s", tc.want, out)
			}
			if strings.Contains(string(out), "AdminDSN returned") {
				t.Fatalf("AdminDSN returned without a DSN\n%s", out)
			}
		})
	}
	t.Run("set is returned", func(t *testing.T) {
		const dsn = "postgres://u:p@127.0.0.1:1/db?sslmode=disable"
		t.Setenv(DSNEnv, dsn)
		t.Setenv(RequirePGEnv, "1")
		if got := AdminDSN(t); got != dsn {
			t.Fatalf("AdminDSN = %q, want %q", got, dsn)
		}
	})
}

func withoutEnv(env []string, names ...string) []string {
	out := env[:0:0]
next:
	for _, kv := range env {
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}
