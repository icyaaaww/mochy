package load

import (
	"fmt"
	"testing"
	"time"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestScaleFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Scale
		wantErr bool
	}{
		{"unset is the plan's 64 x 10", nil, Scale{64, 10}, false},
		{"both set", map[string]string{SessionsEnv: "8", RoundsEnv: "3"}, Scale{8, 3}, false},
		{"one set", map[string]string{RoundsEnv: "2"}, Scale{64, 2}, false},
		{"not a number", map[string]string{SessionsEnv: "many"}, Scale{}, true},
		{"zero", map[string]string{RoundsEnv: "0"}, Scale{}, true},
		{"negative", map[string]string{SessionsEnv: "-4"}, Scale{}, true},
		{"a fraction", map[string]string{SessionsEnv: "2.5"}, Scale{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ScaleFromEnv(env(tt.env))
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("got %+v, %v; want %+v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// The plan: a tool call on every third turn counted across sessions, and
// answers of 300 chunks from the middle round on.
func TestMultiWorkloadShape(t *testing.T) {
	w := Scale{8, 4}.Workload()
	tools, late := 0, 0
	for _, conv := range w.Schedule("") {
		for _, turn := range conv {
			if turn.Tool {
				tools++
			}
			answer := turn.Replies[len(turn.Replies)-1]
			if answer.Chunks == 300 {
				late++
				if turn.Index < 2 || answer.Interval != 30*time.Millisecond {
					t.Fatalf("turn %d answers in 300 chunks at %v", turn.Index, answer.Interval)
				}
			} else if turn.Index >= 2 || answer.Chunks != 4 {
				t.Fatalf("turn %d answers in %d chunks", turn.Index, answer.Chunks)
			}
		}
	}
	if tools != 32/3 || late != 16 {
		t.Fatalf("%d tool turns of 32, %d late answers; want %d and 16", tools, late, 32/3)
	}
}

func TestMultiWorkloadOneRoundHasNoSecondHalf(t *testing.T) {
	for _, conv := range (Scale{3, 1}).Workload().Schedule("") {
		for _, r := range conv[0].Replies {
			if r.Chunks > 4 {
				t.Fatalf("a single round streams %d chunks", r.Chunks)
			}
		}
	}
}

// No two replies of a run report the same tokens, or a ledger could not
// tell a charge counted twice from two replies that happen to match.
func TestReplyUsageIsUnique(t *testing.T) {
	w := Scale{64, 10}.Workload()
	seen := map[[2]int]string{}
	n := 0
	for _, conv := range w.Schedule("") {
		for _, turn := range conv {
			for k, r := range turn.Replies {
				key := [2]int{r.Usage.Prompt, r.Usage.Completion}
				id := fmt.Sprintf("c%d t%d r%d", turn.Conv, turn.Index, k)
				if prev, dup := seen[key]; dup {
					t.Fatalf("%s and %s report the same tokens %v", prev, id, key)
				}
				seen[key] = id
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("no replies")
	}
}

func TestPlanChargesEachReplyToItsSessionsBranch(t *testing.T) {
	w := Scale{3, 4}.Workload()
	p := w.Plan(map[int]string{0: "x", 1: "y"})
	if len(p) != 2 || len(p["x"]) == 0 || len(p["y"]) == 0 {
		t.Fatalf("plan %v: want charges on x and y only, conversation 2 opened no session", p)
	}
	replies := 0
	for _, turn := range w.Schedule("")[0] {
		replies += len(turn.Replies)
	}
	if len(p["x"]) != replies {
		t.Fatalf("x has %d charges, its replies are %d", len(p["x"]), replies)
	}
}

// A workload without Usage keeps the replies as every other load run
// scripts them.
func TestUsageIsOffByDefault(t *testing.T) {
	for _, conv := range testWorkload(2, 2).Schedule("") {
		for _, turn := range conv {
			for _, r := range turn.Replies {
				if r.Usage != nil {
					t.Fatalf("turn %s scripts usage in a workload that did not ask for it", turn.Token)
				}
			}
		}
	}
}

func TestGatesCountEachWayATurnFails(t *testing.T) {
	m := MultiRaw{Raw: Raw{Expected: 10, Called: 9, Results: []Result{
		{}, {Err: "http_500"}, {Err: "RUN_ERROR:x"}, {Err: "http_500"}, {Err: "skipped"}, {Err: "skipped"}, {Err: "skipped"}}},
		Peer: nil, PeerMissing: 2}
	m.Missing = 3
	g := GatesOf(m)
	if g.Errors["http_500"] != 2 || g.Errors["RUN_ERROR:x"] != 1 || len(g.Errors) != 2 {
		t.Fatalf("errors %v", g.Errors)
	}
	if g.Unsent != 3 || g.Unfinished != 5 || g.Calls != 1 {
		t.Fatalf("unsent %d unfinished %d calls %d, want 3 5 1", g.Unsent, g.Unfinished, g.Calls)
	}
}

// cleanRun is a multi-instance run that went to plan: every turn finished
// and showed settled, every call was the planned one, the ledger is what the
// plan charges.
func cleanRun(s Scale) (Workload, MultiRaw) {
	w := s.Workload()
	m := MultiRaw{Branches: map[int]string{}}
	for c, conv := range w.Schedule("") {
		m.Branches[c] = fmt.Sprintf("s%d", c)
		for _, turn := range conv {
			m.Results = append(m.Results, Result{Conv: c, Index: turn.Index})
			m.Expected += len(turn.Replies)
		}
	}
	m.Called = m.Expected
	m.Ledger = cleanLedger(w.Plan(m.Branches))
	m.Ledger.Runs = len(m.Results) // one run per turn
	return w, m
}

func TestMultiProblemsCleanRunPasses(t *testing.T) {
	w, m := cleanRun(Scale{4, 3})
	if got := MultiProblems(w, m); len(got) != 0 {
		t.Fatalf("problems in a clean run: %q", got)
	}
}

func TestMultiProblemsNamesEachGate(t *testing.T) {
	tests := []struct {
		name   string
		break_ func(m *MultiRaw)
		want   string
	}{
		{"a turn in error", func(m *MultiRaw) { m.Results[1].Err = "http_500" }, "turns in error: http_500×1"},
		{"a turn never sent", func(m *MultiRaw) { m.Results[2].Err = "skipped" }, "1 turns never sent"},
		{"a turn never settled on its server", func(m *MultiRaw) { m.Missing = 1 }, "1 on the instance that served them"},
		{"a turn never settled on the peer", func(m *MultiRaw) { m.PeerMissing = 2 }, "2 on its peer"},
		{"a call too many", func(m *MultiRaw) { m.Called++ }, "model calls"},
		{"a call too few", func(m *MultiRaw) { m.Called-- }, "model calls"},
		{"a run too many", func(m *MultiRaw) { m.Ledger.Runs++ }, "run executions for"},
		{"a charge doubled", func(m *MultiRaw) {
			d := m.Ledger.Usage[0]
			d.Request = "dup"
			m.Ledger.Usage = append(m.Ledger.Usage, d)
		}, "extra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, m := cleanRun(Scale{4, 3})
			tt.break_(&m)
			wantProblem(t, MultiProblems(w, m), tt.want)
		})
	}
}
