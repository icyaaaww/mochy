package migrate

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The migration gate must not pass on nothing: with the old checkout
// missing, a migration test skips for a developer and fails under
// DIFFTEST_REQUIRE_OLD=1, which is how make migrate and CI run it.
func TestMissingOldCheckout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		require string
		fails   bool
		out     string
	}{
		{"skips without the requirement", "", false, "--- SKIP: TestImportOIDC"},
		{"skips when the requirement is off", "0", false, "--- SKIP: TestImportOIDC"},
		{"fails under the requirement", "1", true, "DIFFTEST_REQUIRE_OLD=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestImportOIDC$", "-test.v")
			cmd.Env = append(os.Environ(), "DIFFTEST_OLD_SRC="+t.TempDir()+"/none", "DIFFTEST_REQUIRE_OLD="+tc.require)
			out, err := cmd.CombinedOutput()
			if failed := err != nil; failed != tc.fails {
				t.Fatalf("child failed = %v (%v), want %v:\n%s", failed, err, tc.fails, out)
			}
			if !strings.Contains(string(out), tc.out) {
				t.Errorf("child output lacks %q:\n%s", tc.out, out)
			}
		})
	}
}
