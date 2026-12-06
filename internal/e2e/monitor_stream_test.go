//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// streamTicks are the lines the stream test's command prints, one a second.
const streamTicks = 20

// A stream monitor on the user's computer follows a command that prints a
// line a second. Midway the server is restarted: on PostgreSQL A drains
// and B, already up, takes the computer and the monitor over; on SQLite,
// one server at a time, A stops and B starts on its file. Each line wakes
// the conversation, on A and then on B, exactly once and in order, none
// lost across the restart, and the command's exit ends the monitor with
// its code. The command started once.
func TestStreamMonitorOutlivesARestart(t *testing.T) {
	t.Parallel()
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			t.Parallel()
			streamOutlivesARestart(t, eng)
		})
	}
}

func streamOutlivesARestart(t *testing.T, eng engine) {
	r := newMachineRigOn(t, eng)
	command := fmt.Sprintf(`echo x >> starts; i=1; while [ $i -le %d ]; do echo "tick-$i"; i=$((i+1)); sleep 1; done`, streamTicks)
	gate := fakeoai.NewGate()
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_mon", Name: "Monitor", Arguments: jsonArgs(map[string]any{
			"description": "ticks", "prompt": "look at ticks", "command": command})}}},
		fakeoai.Text("set"))
	// One reply for each run a notice wakes, with room to spare.
	for range 2 * streamTicks {
		r.up.Enqueue(fakeoai.Text("noted"))
	}
	adm := r.a.newTree(r.preset, "watch")
	st := r.a.follow(adm, "")
	<-gate.Reached()
	gate.Release()
	if es := st.toEnd(t); text(es) != "set" {
		t.Fatalf("first turn = %q after %s", text(es), types(es))
	}
	id := taskIDs(t, r.up.ChatRequests()[2].Body, "call_mon")["call_mon"]

	eventually(t, "a few lines delivered on A", func() bool { return r.noticeWith("tick-3") })
	if eng.name == sqliteEngine.name {
		r.restartInPlace()
	} else {
		r.handOver()
	}
	if r.noticeWith(fmt.Sprintf("tick-%d", streamTicks)) {
		t.Fatal("the command ended before the restart; the test would prove nothing")
	}
	eventually(t, "the exit's notice taken and the branch idle", func() bool {
		return r.b.monitorStatuses(adm.Tree)[id] == "exited" && r.noticeWith(`status=\"exited\"`) &&
			!r.b.activity()[adm.Branch].Running
	})

	// The last run's request holds the whole conversation: every notice,
	// in the order they came.
	last := r.lastBody()
	var got []int
	for _, m := range regexp.MustCompile(`tick-(\d+)`).FindAllStringSubmatch(last, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	want := make([]int, streamTicks)
	for i := range want {
		want[i] = i + 1
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines delivered %v, want tick-1 to tick-%d each once in order", got, streamTicks)
	}
	if !strings.Contains(last, `status=\"exited\"`) || !strings.Contains(last, `exit=\"0\"`) {
		t.Error("no notice of the command's exit with its code")
	}
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times", strings.Count(string(starts), "x"))
	}
}
