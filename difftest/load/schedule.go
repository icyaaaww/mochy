package load

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// Pacing fixes the model time of every reply: TTFT before the first chunk,
// then Interval before each further one, Chunks text chunks per answer.
type Pacing struct {
	TTFT     time.Duration
	Interval time.Duration
	Chunks   int
}

// Workload is what each run of one level sends.
type Workload struct {
	Conversations int
	Turns         int // per conversation: a new tree, then follow-ups
	// ToolEvery makes every ToolEvery-th turn of the run, counted across
	// conversations, answer with a TodoWrite call before its text; 0: none.
	ToolEvery int
	// Serial sends the conversations one after another instead of all at
	// once, so no two turns share the server's batched work (claim rounds,
	// stream flushes): what each turn asks of the database is then its own
	// and no longer depends on how fast the host and the database are.
	Serial bool
	Pacing Pacing
	// LateFrom, when positive, makes the turns from that index on pace as
	// Late does: a run that starts with short answers and ends streaming
	// long ones.
	LateFrom int
	Late     Pacing
	// Usage scripts every reply's token report, one of its own per reply
	// (replyUsage), so a ledger can tell each charge from the others.
	Usage bool
	// Computer drives the tool turns through a paired computer: the first
	// turn mounts and focuses it with use_environment, and each tool turn
	// runs exec_command on a command that outlives one pollWait, so the
	// per-turn numbers include that call-row churn. Schedule takes the
	// paired machine's id.
	Computer bool
}

// computerCommand runs past execenv's 5s pollWait, so a foreground
// exec_command needs a second process.read round; that round's machine call
// is part of what a computer turn costs. The yield keeps the call in the
// foreground until the command exits; the marker it writes proves the
// command ran on the paired computer and not in a sandbox.
const (
	computerCommand = "echo exec > " + execMarker + "; sleep 6"
	computerYieldMs = 30000
	execMarker      = "exec-ran"
)

// Turn is one user message and the model replies it consumes.
type Turn struct {
	Conv, Index int
	Lane        string
	Token       string // unique in the run; the answer and the preview carry it
	Text        string // the user message
	Tool        bool
	// Computer offers the mounted computer's tools; Machine mounts it on
	// the request (the first turn of each conversation).
	Computer bool
	Machine  string
	Replies  []fakeup.Reply
}

// ModelTime is the paced time of the turn's replies.
func (t Turn) ModelTime() time.Duration {
	var d time.Duration
	for _, r := range t.Replies {
		d += r.Paced()
	}
	return d
}

// Schedule is the turns of each conversation, in send order. machineID is
// the paired computer's id for a computer workload, empty otherwise; the
// workload itself stays immutable.
func (w Workload) Schedule(machineID string) [][]Turn {
	out := make([][]Turn, w.Conversations)
	for c := range out {
		lane := fmt.Sprintf("c%d", c)
		for i := 0; i < w.Turns; i++ {
			n := c*w.Turns + i
			tool := w.ToolEvery > 0 && n%w.ToolEvery == w.ToolEvery-1
			machine := ""
			if w.Computer && i == 0 {
				machine = machineID
			}
			out[c] = append(out[c], w.turn(c, i, lane, fmt.Sprintf("tok-c%d-t%d", c, i), tool, machine))
		}
	}
	return out
}

// Warmup is the one excluded turn each system gets before a run, with a
// tool call so both paths are warm.
func (w Workload) Warmup() Turn { return w.turn(-1, 0, "warm", "tok-warm", true, "") }

func (w Workload) turn(conv, i int, lane, token string, tool bool, machine string) Turn {
	t := Turn{Conv: conv, Index: i, Lane: lane, Token: token, Tool: tool, Machine: machine,
		Computer: w.Computer && conv >= 0,
		Text:     "turn " + token + " " + fakeup.Marker(lane)}
	p := w.pacing(i)
	switch {
	case t.Computer && machine != "":
		// Focus the machine the request mounts; without this round the
		// branch has no focus and exec_command cannot reach it.
		args, _ := json.Marshal(map[string]any{"environment_id": machine})
		t.Replies = append(t.Replies, fakeup.Reply{Delay: p.TTFT, Interval: p.Interval,
			Calls: []fakeup.Call{{Name: "use_environment", Args: string(args)}}})
	case t.Computer && tool:
		args, _ := json.Marshal(map[string]any{"cmd": computerCommand, "shell": "/bin/sh", "yield_time_ms": computerYieldMs})
		t.Replies = append(t.Replies, fakeup.Reply{Delay: p.TTFT, Interval: p.Interval,
			Calls: []fakeup.Call{{Name: "exec_command", Args: string(args)}}})
	case tool:
		args, _ := json.Marshal(map[string]any{"todos": []any{map[string]any{
			"content": "step " + token, "activeForm": "doing " + token, "status": "in_progress"}}})
		t.Replies = append(t.Replies, fakeup.Reply{Delay: p.TTFT, Interval: p.Interval,
			Calls: []fakeup.Call{{Name: "TodoWrite", Args: string(args)}}})
	}
	chunks := max(p.Chunks, 1)
	answer := "answer " + token + strings.Repeat(" lorem", chunks)
	t.Replies = append(t.Replies, fakeup.Reply{Text: answer, Chunks: chunks, Delay: p.TTFT, Interval: p.Interval})
	if w.Usage && conv >= 0 {
		for k := range t.Replies {
			u := w.replyUsage(conv, i, k)
			t.Replies[k].Usage = &u
		}
	}
	return t
}

// pacing is the pacing of turn i.
func (w Workload) pacing(i int) Pacing {
	if w.LateFrom > 0 && i >= w.LateFrom {
		return w.Late
	}
	return w.Pacing
}

// replyUsage is the token report of reply k of turn i of conversation conv:
// no two replies of a run share a prompt or a completion count.
func (w Workload) replyUsage(conv, i, k int) fakeup.Usage {
	n := (conv*w.Turns+i)*2 + k
	return fakeup.Usage{Prompt: 1000 + n, Completion: 10 + n}
}
