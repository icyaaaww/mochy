package load

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

func testWorkload(c, every int) Workload {
	return Workload{Conversations: c, Turns: 5, ToolEvery: every,
		Pacing: Pacing{TTFT: 150 * time.Millisecond, Interval: 40 * time.Millisecond, Chunks: 4}}
}

func TestScheduleShape(t *testing.T) {
	tests := []struct {
		name        string
		c, every    int
		wantTurns   int
		wantTools   int
		wantIndexes int // distinct turn positions that carry a tool call
	}{
		{"one conversation", 1, 4, 5, 1, 1},
		{"eight conversations", 8, 4, 40, 10, 5},
		{"no tools", 3, 0, 15, 0, 0},
		{"every turn", 2, 1, 10, 10, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sched := testWorkload(tt.c, tt.every).Schedule("")
			if len(sched) != tt.c {
				t.Fatalf("%d conversations, want %d", len(sched), tt.c)
			}
			tokens, positions := map[string]bool{}, map[int]bool{}
			turns, tools := 0, 0
			for c, conv := range sched {
				for i, turn := range conv {
					turns++
					if turn.Conv != c || turn.Index != i {
						t.Fatalf("turn at %d/%d says %d/%d", c, i, turn.Conv, turn.Index)
					}
					if tokens[turn.Token] {
						t.Fatalf("token %s repeats", turn.Token)
					}
					tokens[turn.Token] = true
					if turn.Lane != conv[0].Lane || !strings.Contains(turn.Text, fakeup.Marker(turn.Lane)) {
						t.Fatalf("turn %s does not route to its conversation's lane", turn.Token)
					}
					if turn.Tool {
						tools++
						positions[i] = true
					}
				}
			}
			if turns != tt.wantTurns || tools != tt.wantTools || len(positions) != tt.wantIndexes {
				t.Fatalf("turns %d tools %d positions %d, want %d %d %d",
					turns, tools, len(positions), tt.wantTurns, tt.wantTools, tt.wantIndexes)
			}
		})
	}
}

func TestTurnReplies(t *testing.T) {
	w := testWorkload(1, 1)
	text := w.turn(0, 0, "l", "tok-x", false, "")
	tool := w.turn(0, 1, "l", "tok-y", true, "")
	if len(text.Replies) != 1 || len(text.Replies[0].Calls) != 0 {
		t.Fatalf("text turn replies %+v, want one answer", text.Replies)
	}
	if len(tool.Replies) != 2 || len(tool.Replies[0].Calls) != 1 || tool.Replies[0].Calls[0].Name != "TodoWrite" {
		t.Fatalf("tool turn replies %+v, want TodoWrite then an answer", tool.Replies)
	}
	for _, turn := range []Turn{text, tool} {
		last := turn.Replies[len(turn.Replies)-1]
		if !strings.Contains(last.Text, turn.Token) {
			t.Fatalf("answer %q lacks token %s, so the preview could not be matched", last.Text, turn.Token)
		}
	}
	// The answer streams 4 chunks: 150 + 3*40; the call is one chunk: 150.
	if got, want := text.ModelTime(), 270*time.Millisecond; got != want {
		t.Fatalf("text model time %v, want %v", got, want)
	}
	if got, want := tool.ModelTime(), 420*time.Millisecond; got != want {
		t.Fatalf("tool model time %v, want %v", got, want)
	}
	if warm := w.Warmup(); !warm.Tool || warm.Lane == "c0" {
		t.Fatalf("warm-up %+v must use a tool and its own lane", warm)
	}
}

// A computer workload focuses the mounted machine on each conversation's
// first turn and runs exec_command on its tool turns; the warm-up stays a
// TodoWrite turn on its own lane.
func TestComputerSchedule(t *testing.T) {
	w := testWorkload(2, 4)
	w.Computer = true
	for c, conv := range w.Schedule("m1") {
		if first := conv[0]; first.Machine != "m1" || !first.Computer ||
			len(first.Replies) != 2 || first.Replies[0].Calls[0].Name != "use_environment" {
			t.Fatalf("conversation %d first turn %+v, want use_environment on the machine then an answer", c, first)
		}
		for i, turn := range conv {
			if turn.Machine != "" && i != 0 {
				t.Fatalf("conversation %d turn %d mounts the machine again", c, i)
			}
			if i == 0 || !turn.Tool {
				continue
			}
			call := turn.Replies[0].Calls[0]
			var a struct {
				Cmd         string
				YieldTimeMs int `json:"yield_time_ms"`
			}
			if call.Name != "exec_command" || json.Unmarshal([]byte(call.Args), &a) != nil {
				t.Fatalf("conversation %d turn %d call %+v, want exec_command", c, i, call)
			}
			// The command must outlive one 5s poll, so its turn carries the
			// churn the budget row records.
			if a.Cmd != computerCommand || time.Duration(a.YieldTimeMs)*time.Millisecond <= 5*time.Second {
				t.Fatalf("conversation %d turn %d runs %q for %d ms, want it past pollWait", c, i, a.Cmd, a.YieldTimeMs)
			}
		}
	}
	if warm := w.Warmup(); warm.Machine != "" || warm.Computer || warm.Replies[0].Calls[0].Name != "TodoWrite" {
		t.Fatalf("warm-up %+v must stay a plain tool turn", warm)
	}
}
