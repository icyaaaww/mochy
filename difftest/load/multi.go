package load

import (
	"fmt"
	"strconv"
	"time"
)

// The scale of the multi-instance run is set by these variables; unset,
// it is the plan's 64 sessions of 10 rounds.
const (
	SessionsEnv     = "DIFFTEST_MULTI_SESSIONS"
	RoundsEnv       = "DIFFTEST_MULTI_ROUNDS"
	DefaultSessions = 64
	DefaultRounds   = 10
	// Instances is how many new servers share the database.
	Instances = 2
)

// Scale is how many sessions run at once and how many rounds each sends.
type Scale struct{ Sessions, Rounds int }

// ScaleFromEnv reads the scale through getenv; a value that is not a
// positive whole number is an error, not a default.
func ScaleFromEnv(getenv func(string) string) (Scale, error) {
	s := Scale{DefaultSessions, DefaultRounds}
	for _, f := range []struct {
		name string
		into *int
	}{{SessionsEnv, &s.Sessions}, {RoundsEnv, &s.Rounds}} {
		v := getenv(f.name)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Scale{}, fmt.Errorf("load: %s=%q: want a positive whole number", f.name, v)
		}
		*f.into = n
	}
	return s, nil
}

// Workload is the plan's: a tool call on every third turn, answers of 4
// chunks, and from the middle round on answers of 300 chunks 30 ms apart.
// A single round has no second half. Every reply reports tokens of its own.
func (s Scale) Workload() Workload {
	w := Workload{Conversations: s.Sessions, Turns: s.Rounds, ToolEvery: 3, Usage: true,
		Pacing: Pacing{TTFT: 150 * time.Millisecond, Interval: 40 * time.Millisecond, Chunks: 4}}
	if s.Rounds > 1 {
		w.LateFrom = s.Rounds / 2
		w.Late = Pacing{TTFT: 150 * time.Millisecond, Interval: 30 * time.Millisecond, Chunks: 300}
	}
	return w
}

// Plan is the charges the workload scripts, by the branch of each session.
// branches maps a conversation to the session its first turn opened; a
// conversation that opened none is an error of its own and has no charges.
func (w Workload) Plan(branches map[int]string) Plan {
	p := Plan{}
	for _, conv := range w.Schedule("") {
		for _, t := range conv {
			b, ok := branches[t.Conv]
			for _, r := range t.Replies {
				if ok {
					p[b] = append(p[b], Charge{int64(r.Usage.Prompt), int64(r.Usage.Completion)})
				}
			}
		}
	}
	return p
}

// Gates are the counts a multi-instance run answers for; every one is 0 in
// a run that passes.
type Gates struct {
	Errors     map[string]int // turns that ended in an error
	Unsent     int            // turns never sent: their conversation opened no session
	Unfinished int            // finished turns a list never showed settled, on either instance
	Calls      int            // model calls off the plan
}

// GatesOf counts what went wrong in a run.
func GatesOf(m MultiRaw) Gates {
	g := Gates{Errors: map[string]int{}, Unfinished: m.Missing + m.PeerMissing, Calls: abs(m.Called - m.Expected)}
	for _, r := range m.Results {
		switch r.Err {
		case "":
		case "skipped":
			g.Unsent++
		default:
			g.Errors[r.Err]++
		}
	}
	return g
}

func abs(n int) int { return max(n, -n) }

// MultiProblems is every way the run failed its plan: a turn in error, not
// sent or not settled, a model call off the plan, and what the ledger gets
// wrong (CheckLedger). Latency is not among them.
func MultiProblems(w Workload, m MultiRaw) []string {
	g := GatesOf(m)
	var out []string
	if n := len(g.Errors); n > 0 {
		out = append(out, "turns in error: "+errorText(g.Errors))
	}
	if g.Unsent > 0 {
		out = append(out, fmt.Sprintf("%d turns never sent", g.Unsent))
	}
	if g.Unfinished > 0 {
		out = append(out, fmt.Sprintf("%d turns never showed settled (%d on the instance that served them, %d on its peer)",
			g.Unfinished, m.Missing, m.PeerMissing))
	}
	if g.Calls > 0 {
		out = append(out, fmt.Sprintf("%d model calls, the plan has %d", m.Called, m.Expected))
	}
	// A run is admitted once per turn sent: fewer means a turn left no run,
	// more that a turn ran twice.
	if sent := len(m.Results) - g.Unsent; m.Ledger.Runs != sent {
		out = append(out, fmt.Sprintf("%d run executions for %d turns sent", m.Ledger.Runs, sent))
	}
	return append(out, CheckLedger(w.Plan(m.Branches), m.Ledger)...)
}

// MultiReport is what a multi-instance run writes to .cache/load: the
// gates' counts and the latencies, which are only reported.
type MultiReport struct {
	Sessions   int                `json:"sessions"`
	Rounds     int                `json:"rounds"`
	Instances  int                `json:"instances"`
	NewTree    string             `json:"new_tree"`
	Turns      int                `json:"turns"`
	Gates      Gates              `json:"gates"`
	ModelCalls [2]int             `json:"model_calls_made_and_planned"`
	UsageRows  int                `json:"usage_rows"`
	Runs       int                `json:"runs"`
	Served     [Instances]int     `json:"turns_served_by_instance"`
	WallS      float64            `json:"wall_s"`
	LatencyP50 float64            `json:"latency_p50_ms"`
	LatencyP95 float64            `json:"latency_p95_ms"`
	ServedP95  float64            `json:"settle_on_serving_list_p95_ms"`
	PeerP95    float64            `json:"settle_on_peer_list_p95_ms"`
	CPUS       [Instances]float64 `json:"cpu_s_by_instance"`
	PeakRSSMiB [Instances]float64 `json:"peak_rss_mib_by_instance"`
}

func reportOf(s Scale, tree string, m MultiRaw) MultiReport {
	met := MetricsOf(m.Raw)
	r := MultiReport{Sessions: s.Sessions, Rounds: s.Rounds, Instances: Instances, NewTree: tree, Turns: len(m.Results),
		Gates: GatesOf(m), ModelCalls: [2]int{m.Called, m.Expected}, UsageRows: len(m.Ledger.Usage), Runs: m.Ledger.Runs,
		Served: m.Served, WallS: m.Wall.Seconds(), LatencyP50: met.LatencyP50, LatencyP95: met.LatencyP95, ServedP95: met.ListP95}
	var peer []float64
	for _, d := range m.Peer {
		peer = append(peer, ms(d))
	}
	r.PeerP95 = Percentile(peer, 95)
	for i, u := range m.Procs {
		r.CPUS[i], r.PeakRSSMiB[i] = u.CPU.Seconds(), float64(u.PeakRSS)/(1<<20)
	}
	return r
}
