//go:build e2e

package e2e

import (
	"os"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// crash kills the client without a word, as a power cut or an OOM kill
// would, and waits for it to be gone. Unlike stop it gives the client no
// chance to stop its commands.
func (c *computer) crash() {
	c.t.Helper()
	if err := c.cmd.Process.Kill(); err != nil {
		c.t.Fatal(err)
	}
	<-c.done
}

// The client is killed (not stopped) while a background command runs on its
// computer. The command is not the client's child, so it lives on and
// prints while no client is there. The restarted client finds the command
// from its record and the server reads it on from where it left off: every
// line of output reaches the model exactly once, across the receipt and the
// notice, the exit code is the command's own, and the command was started
// once. The server looks for the command again 30 s after it lost it
// (machine/domain.OfflineRetry: an await whose machine is unreachable is
// rerun after that wait), even though the client is back at once, so this
// test takes that long.
func TestClientKilledMidCommand(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	const polled = `echo x >> starts; echo $$ > polled.pid; echo out-$((10+1))
while [ ! -e mid ]; do sleep 0.05; done; echo out-$((10+2)); touch printed-mid
while [ ! -e go ]; do sleep 0.05; done; echo out-$((10+3)); exit 5`
	branch, _ := r.startOnA([]fakeoai.Reply{fakeoai.Text("noted"), fakeoai.Text("noted")}, polled)

	r.pc.crash()
	if !r.pc.alive("polled.pid") {
		t.Fatal("the command died with its client")
	}
	testkit.Eventually(t, "the computer offline", testkit.Patience, func() bool { return !r.a.online(r.pc.id) })
	// A line printed while no client is there.
	if err := os.WriteFile(r.pc.path("mid"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, "the line printed with no client", testkit.Patience, func() bool {
		_, err := os.Stat(r.pc.path("printed-mid"))
		return err == nil
	})

	r.pc.start()
	testkit.Eventually(t, "the computer online again", bootTimeout, func() bool { return r.a.online(r.pc.id) })
	if !r.pc.alive("polled.pid") {
		t.Fatal("the restarted client stopped the command")
	}
	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, "the task ended", bootTimeout, func() bool { return r.a.tasks(branch)["call_a"].Status == "failed" })
	var last string
	testkit.Eventually(t, "its exit notified", bootTimeout, func() bool {
		last = r.lastBody()
		return strings.Contains(last, "Process exited with code 5")
	})
	// The last request holds the conversation: the receipt, then the
	// notice. Each line of output is in one of them, once.
	for _, s := range []string{"Process exited with code 5", "out-11", "out-12", "out-13"} {
		if n := strings.Count(last, s); n != 1 {
			t.Fatalf("%q in the last request %d times, want once:\n%s", s, n, last)
		}
	}
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times", strings.Count(string(starts), "x"))
	}
}
