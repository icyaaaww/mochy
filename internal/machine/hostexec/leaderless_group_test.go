//go:build darwin || linux

package hostexec

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// A command's group can outlive its leader, and the group id is not reused
// while a member lives. That makes the group ours only when the record holds
// the leader's start time: a record without one proves nothing about who the
// group belongs to, so it is never signalled.
func TestLeaderlessGroupIsOursOnlyWithAStartTime(t *testing.T) {
	// The shell leads a group of its own, leaves a member behind and exits.
	cmd := exec.Command("sh", "-c", "sleep 60 >/dev/null 2>&1 & echo $!")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	member, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("member pid %q: %v", out, err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) }) // the member may have ended already

	if !groupAlive(pgid) {
		t.Fatalf("group %d (member %d) is not alive: the premise of the case is gone", pgid, member)
	}
	if _, ok := procStart(pgid); ok {
		t.Fatalf("the leader %d still runs: the case needs a group without its leader", pgid)
	}
	if !(meta{PGID: pgid, Start: "recorded"}).owns() {
		t.Fatal("a live group of a recorded leader is not owned")
	}
	if (meta{PGID: pgid}).owns() {
		t.Fatal("a group without a recorded start time is owned")
	}
}
