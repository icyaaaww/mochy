package hostexec

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
)

// startLeader starts argv as the leader of a session, hence of a group of
// its own, and returns the group id. The test reaps it at cleanup.
func startLeader(t *testing.T, argv ...string) (*exec.Cmd, int) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // the group may be gone already
		_ = cmd.Wait()                                      // the error is the exit status of what was killed
	})
	return cmd, cmd.Process.Pid
}

// On macOS a group whose members are all zombies (exited, not yet reaped)
// answers a signal with EPERM, where Linux says it worked. The group is
// then over for the executor: not alive, not the command's, and stopping
// it is not an error.
func TestZombieOnlyGroupIsGoneAndStoppingItIsNotAnError(t *testing.T) {
	// Control: a group with a running member is alive and the command's.
	_, livePGID := startLeader(t, "sleep", "30")
	start, ok := procStart(livePGID)
	if !ok {
		t.Fatal("the running leader has no start time")
	}
	if m := (meta{PGID: livePGID, Start: start}); !groupAlive(livePGID) || !m.owns() {
		t.Fatal("a running group is not alive or not owned")
	}

	// The leader exits and is not waited for.
	_, zombie := startLeader(t, "sh", "-c", "exit 0")
	testkit.Eventually(t, "the leader to be a zombie", testkit.Patience, func() bool {
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(zombie)).Output()
		return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
	})
	// The premise, so that a macOS that stops answering EPERM fails here and
	// not in the checks below.
	if err := syscall.Kill(-zombie, 0); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("kill(-zombie group, 0) = %v, want EPERM", err)
	}

	zombieStart, _ := procStart(zombie) // a zombie keeps its start time; "" would make owns() skip the pid check
	m := meta{PGID: zombie, Start: zombieStart}
	if groupAlive(zombie) {
		t.Fatal("a group of zombies is alive")
	}
	if m.owns() {
		t.Fatal("a group of zombies is the command's")
	}
	// The stop signals take the EPERM as the end of the group, not as a
	// failure: they return nothing to fail with.
	m.signal(stopTerm)
	m.signal(stopKill)
}
