package load

import (
	"fmt"
	"maps"
	"slices"
)

// Metrics are one run's numbers. Latencies are in ms; Latency* is send to
// RUN_FINISHED minus the turn's paced model time.
type Metrics struct {
	Turns      int            `json:"turns"`
	OK         int            `json:"ok"`
	Errors     map[string]int `json:"errors"`
	LatencyP50 float64        `json:"latency_p50_ms"`
	LatencyP95 float64        `json:"latency_p95_ms"`
	LatencyP99 float64        `json:"latency_p99_ms"`
	FirstP50   float64        `json:"first_frame_p50_ms"`
	FirstP95   float64        `json:"first_frame_p95_ms"`
	Throughput float64        `json:"turns_per_s"`
	ListP50    float64        `json:"list_settle_p50_ms"`
	ListP95    float64        `json:"list_settle_p95_ms"`
	ListMax    float64        `json:"list_settle_max_ms"`
	ListMissed int            `json:"list_missed"`
	// ListSamples is how many list-settle delays the run had; 0 means the
	// p95 above has no sample behind it.
	ListSamples int `json:"list_settle_samples"`
	// Pacing, from the fake upstream's own send times (turns with both):
	// PaceOver is the real model time less the paced one, the timer's
	// overshoot; Net is send to RUN_FINISHED less the real model time, the
	// latency the server itself adds.
	PaceOverP50 float64 `json:"pace_over_p50_ms"`
	PaceOverP95 float64 `json:"pace_over_p95_ms"`
	NetP50      float64 `json:"net_latency_p50_ms"`
	NetP95      float64 `json:"net_latency_p95_ms"`
	NetP99      float64 `json:"net_latency_p99_ms"`
	// Per finished turn, over the measured phase.
	Commits  float64 `json:"commits_per_turn"`
	Inserted float64 `json:"tup_inserted_per_turn"`
	Updated  float64 `json:"tup_updated_per_turn"`
	Deleted  float64 `json:"tup_deleted_per_turn"`
	Blocks   float64 `json:"blks_per_turn"`
	// On the wire, per finished turn over the measured phase and its
	// settle (Counted runs only): statements, transactions, round trips
	// (pgwire.Counts). Unsettled: the wire never went quiet.
	Counted      bool    `json:"counted,omitempty"`
	Statements   float64 `json:"statements_per_turn,omitempty"`
	Transactions float64 `json:"transactions_per_turn,omitempty"`
	RoundTrips   float64 `json:"round_trips_per_turn,omitempty"`
	Uncounted    int64   `json:"uncounted_connections,omitempty"`
	Unsettled    bool    `json:"unsettled,omitempty"`
	// Idle is commits per second with nothing sent, after the phase.
	IdleCommits float64 `json:"idle_commits_per_s"`
	CPU         float64 `json:"cpu_s"`        // the measured phase
	CPULife     float64 `json:"cpu_life_s"`   // the whole process
	PeakRSS     float64 `json:"peak_rss_mib"` // the whole process
	Frames      int     `json:"activity_frames"`
	Reconnects  int     `json:"activity_reconnects"`
	WallS       float64 `json:"wall_s"`
	// Upstream model calls planned and made; one tool result as sent.
	Expected   int    `json:"model_calls_expected"`
	Called     int    `json:"model_calls"`
	ToolResult string `json:"tool_result_sample"`
}

// MetricsOf takes the numbers of one run.
func MetricsOf(r Raw) Metrics {
	m := Metrics{Turns: len(r.Results), Errors: map[string]int{}, ListMissed: r.Missing, Frames: r.Frames, Reconnects: r.Reconnects,
		CPU: r.CPU.Seconds(), CPULife: r.Life.CPU.Seconds(), PeakRSS: float64(r.Life.PeakRSS) / (1 << 20),
		IdleCommits: float64(r.Idle.Commits) / idleWindow.Seconds(),
		WallS:       r.Wall.Seconds(), Expected: r.Expected, Called: r.Called, ToolResult: r.ToolResult}
	var lat, first, list, over, net []float64
	for _, x := range r.Results {
		if x.Err != "" {
			m.Errors[x.Err]++
			continue
		}
		m.OK++
		key := [2]int{x.Conv, x.Index}
		lat = append(lat, ms(x.Latency-r.Model[key]))
		first = append(first, ms(x.FirstFrame))
		if a, ok := r.Actual[key]; ok {
			over, net = append(over, ms(a-r.Model[key])), append(net, ms(x.Latency-a))
		}
	}
	m.PaceOverP50, m.PaceOverP95 = Percentile(over, 50), Percentile(over, 95)
	m.NetP50, m.NetP95, m.NetP99 = Percentile(net, 50), Percentile(net, 95), Percentile(net, 99)
	for _, d := range r.Delays {
		list = append(list, ms(d))
	}
	m.LatencyP50, m.LatencyP95, m.LatencyP99 = Percentile(lat, 50), Percentile(lat, 95), Percentile(lat, 99)
	m.FirstP50, m.FirstP95 = Percentile(first, 50), Percentile(first, 95)
	m.ListP50, m.ListP95, m.ListMax = Percentile(list, 50), Percentile(list, 95), Percentile(list, 100)
	m.ListSamples = len(list)
	if r.Wall > 0 {
		m.Throughput = float64(m.OK) / r.Wall.Seconds()
	}
	if n := float64(m.OK); n > 0 {
		m.Commits, m.Inserted = float64(r.DB.Commits)/n, float64(r.DB.Inserted)/n
		m.Updated, m.Deleted, m.Blocks = float64(r.DB.Updated)/n, float64(r.DB.Deleted)/n, float64(r.DB.Blocks)/n
		if w := r.Wire; w != nil {
			m.Counted, m.Uncounted, m.Unsettled = true, w.Uncounted, r.Unsettled
			m.Statements, m.Transactions, m.RoundTrips = float64(w.Statements)/n, float64(w.Transactions)/n, float64(w.RoundTrips)/n
		}
	}
	return m
}

// Problems are what makes a run fail: turns that ended in an error (or
// were never sent), finished turns the list never showed settled, and
// upstream calls that differ from the plan. Latency and throughput are
// only reported.
func (m Metrics) Problems() []string {
	var out []string
	if n := m.Turns - m.OK; n > 0 {
		out = append(out, fmt.Sprintf("%d of %d turns failed: %s", n, m.Turns, errorText(m.Errors)))
	}
	if m.ListMissed > 0 {
		out = append(out, fmt.Sprintf("%d finished turns never showed settled in the list", m.ListMissed))
	}
	if m.Called != m.Expected {
		out = append(out, fmt.Sprintf("%d model calls, the plan has %d", m.Called, m.Expected))
	}
	if m.Uncounted > 0 {
		out = append(out, fmt.Sprintf("%d database connections the counting proxy could not read", m.Uncounted))
	}
	if m.Unsettled {
		out = append(out, fmt.Sprintf("the database never went quiet within %s of the last turn", settleLimit))
	}
	return out
}

// Level is one system at one concurrency: every run, and the median and
// spread of each number.
type Level struct {
	System        string            `json:"system"`
	Conversations int               `json:"conversations"`
	Runs          []Metrics         `json:"runs"`
	Summary       map[string]Spread `json:"summary"`
	Errors        map[string]int    `json:"errors"` // summed over the runs
}

// summarised are the numbers a Level summarises, by their JSON name.
var summarised = map[string]func(Metrics) float64{
	"latency_p50_ms":        func(m Metrics) float64 { return m.LatencyP50 },
	"latency_p95_ms":        func(m Metrics) float64 { return m.LatencyP95 },
	"latency_p99_ms":        func(m Metrics) float64 { return m.LatencyP99 },
	"first_frame_p50_ms":    func(m Metrics) float64 { return m.FirstP50 },
	"first_frame_p95_ms":    func(m Metrics) float64 { return m.FirstP95 },
	"turns_per_s":           func(m Metrics) float64 { return m.Throughput },
	"list_settle_p50_ms":    func(m Metrics) float64 { return m.ListP50 },
	"list_settle_p95_ms":    func(m Metrics) float64 { return m.ListP95 },
	"list_settle_max_ms":    func(m Metrics) float64 { return m.ListMax },
	"pace_over_p50_ms":      func(m Metrics) float64 { return m.PaceOverP50 },
	"pace_over_p95_ms":      func(m Metrics) float64 { return m.PaceOverP95 },
	"net_latency_p50_ms":    func(m Metrics) float64 { return m.NetP50 },
	"net_latency_p95_ms":    func(m Metrics) float64 { return m.NetP95 },
	"net_latency_p99_ms":    func(m Metrics) float64 { return m.NetP99 },
	"commits_per_turn":      func(m Metrics) float64 { return m.Commits },
	"tup_inserted_per_turn": func(m Metrics) float64 { return m.Inserted },
	"tup_updated_per_turn":  func(m Metrics) float64 { return m.Updated },
	"tup_deleted_per_turn":  func(m Metrics) float64 { return m.Deleted },
	"blks_per_turn":         func(m Metrics) float64 { return m.Blocks },
	"cpu_s":                 func(m Metrics) float64 { return m.CPU },
	"cpu_ms_per_turn":       func(m Metrics) float64 { return 1000 * m.CPU / float64(max(m.OK, 1)) },
	"peak_rss_mib":          func(m Metrics) float64 { return m.PeakRSS },
	"idle_commits_per_s":    func(m Metrics) float64 { return m.IdleCommits },
	"statements_per_turn":   func(m Metrics) float64 { return m.Statements },
	"transactions_per_turn": func(m Metrics) float64 { return m.Transactions },
	"round_trips_per_turn":  func(m Metrics) float64 { return m.RoundTrips },
}

// Summarise fills Summary and Errors from Runs.
func (l *Level) Summarise() {
	l.Summary, l.Errors = map[string]Spread{}, map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(summarised)) {
		var xs []float64
		for _, m := range l.Runs {
			xs = append(xs, summarised[name](m))
		}
		l.Summary[name] = SpreadOf(xs)
	}
	for _, m := range l.Runs {
		for k, n := range m.Errors {
			l.Errors[k] += n
		}
	}
}
