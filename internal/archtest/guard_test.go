package archtest

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGuard runs the shape and ratchet guards (scripts/guard) as part of go
// test, so every route that runs the tests runs them too. Commit hygiene
// needs the staged diff and gitleaks; it stays in the pre-commit hook and CI.
func TestGuard(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{"shape.sh", "ratchet.sh"} {
		cmd := exec.Command("bash", filepath.Join("scripts", "guard", script))
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", script, err, out)
		} else if script == "shape.sh" {
			t.Logf("%s", out)
		}
	}
}
