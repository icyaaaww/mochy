package archtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the real shell pipeline, including the exit status of go test,
// without building a previous release or starting a database.
func TestRollbackCheck(t *testing.T) {
	t.Parallel()
	f := newGuardFixture(t)
	for _, rel := range []string{"scripts/rollback-check.sh", "scripts/guard/rollback.py"} {
		b, err := os.ReadFile(filepath.Join(moduleRoot, rel))
		if err != nil {
			t.Fatal(err)
		}
		f.write(filepath.Join(f.mod, rel), string(b), 0o644)
	}
	f.write(filepath.Join(f.mod, "cmd/server/main.go"), "package main\n", 0o644)
	f.git("add", "-A")
	f.git("commit", "-qm", "test(fixture): server without ticket history")
	f.write(filepath.Join(filepath.Dir(f.root), "bin/go"), `#!/bin/sh
case "$*" in
  build\ *) exit 0 ;;
  test\ *" -json "*) cat events; exit "$STATUS" ;;
  *) exit 2 ;;
esac
`, 0o755)
	check := func(events, status string, want int, diagnostics ...string) {
		t.Helper()
		f.write(filepath.Join(f.mod, "events"), events, 0o644)
		out, code := f.run(f.mod, []string{"TEST_DATABASE_DSN=unused", "STATUS=" + status},
			"bash", "scripts/rollback-check.sh", "HEAD")
		if code != want {
			t.Fatalf("exit %d, want %d:\n%s", code, want, out)
		}
		for _, message := range diagnostics {
			if !strings.Contains(out, message) {
				t.Errorf("missing %q in output:\n%s", message, out)
			}
		}
	}
	event := func(action, test string) string {
		return `{"Package":"github.com/mochyai/mochy/internal/e2e","Action":"` + action + `","Test":"` + test + `"}` + "\n"
	}
	const parent = "TestRollbackCompat"
	var events, renamed string
	var missing []string
	for _, sub := range []string{
		"salvage_dual_node_compat", "salvage_open_keep_takeover", "salvage_deferred_stop_rollback",
		"native_epoch_and_delta_compat", "native_compaction_upto_compat", "native_delegate_fork_compat",
	} {
		name := parent + "/" + sub
		events += event("pass", name)
		renamed += event("pass", name+"_extra")
		missing = append(missing, name+" did not pass")
	}
	end := event("pass", parent) + `{"Package":"github.com/mochyai/mochy/internal/e2e","Action":"pass"}` + "\n"
	check(events+end, "0", 0, "rollback-check: ok")
	check(events+end, "7", 1, "rollback-check: FAIL")
	check(renamed+end, "0", 1, missing...)
	const child = parent + "/native_compaction_upto_compat"
	skipped := strings.Replace(events, event("pass", child), event("skip", child), 1)
	check(skipped+end, "0", 1, child+" did not pass")

	f.write(filepath.Join(f.mod, "internal/identity/app/ticket.go"), "package app\n", 0o644)
	f.git("add", filepath.Join(f.mod, "internal/identity/app/ticket.go"))
	f.git("commit", "-qm", "test(fixture): ticket provider")
	check(events+end, "0", 1, "TestRollbackIdentityCompat did not pass")
	check(event("pass", "TestRollbackIdentityCompat")+events+end, "0", 0, "rollback-check: ok")
}
