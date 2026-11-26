package load

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// Budget is load/budget.json: what the new server may ask the database per finished
// turn under one fixed workload, counted on the wire (pgwire). PerTurn is
// what Reference's tree read on an idle host. A check runs HEAD and
// Reference side by side and reads HEAD as PerTurn plus the difference
// between the two (Paired): the host's load stretches both alike, so it
// drops out. A reading above its recorded value by more than Tolerance
// fails; one below by more is reported. Reference must be a commit on main
// (merges are squashed, so a branch commit is gone after its merge): the
// change that lowered the numbers lands first, and a later commit moves
// Reference to it and re-records.
type Budget struct {
	Note      string     `json:"note"`
	Workload  BudgetLoad `json:"workload"`
	Tolerance float64    `json:"tolerance"` // a fraction: 0.05 is 5%
	// Runs is how many paired runs a check takes; the median of their
	// differences is what is compared, so one run's stray batching cannot
	// decide a check alone.
	Runs int `json:"runs"`
	// Reference is the commit whose tree PerTurn was measured on.
	Reference string        `json:"reference"`
	PerTurn   BudgetPerTurn `json:"per_turn"`
	// Computer is the row for the computer workload, nil when there is
	// none: the tool turns run exec_command on a paired computer. It has
	// the top level's shape because the same methods read and check both
	// rows; a separate row type would split the JSON shape from them.
	Computer *Budget `json:"computer,omitempty"`
}

// BudgetLoad is the workload the numbers hold for.
type BudgetLoad struct {
	Conversations int  `json:"conversations"`
	Turns         int  `json:"turns"`
	ToolEvery     int  `json:"tool_every"`
	TTFTMs        int  `json:"ttft_ms"`
	IntervalMs    int  `json:"interval_ms"`
	Chunks        int  `json:"chunks"`
	Serial        bool `json:"serial"`
	// Computer runs the tool turns through a paired computer.
	Computer bool `json:"computer,omitempty"`
}

// BudgetPerTurn are the recorded numbers per finished turn.
type BudgetPerTurn struct {
	Statements   float64 `json:"statements"`
	Transactions float64 `json:"transactions"`
	RoundTrips   float64 `json:"round_trips"`
}

// ReadBudget loads the budget file at path.
func ReadBudget(path string) (Budget, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Budget{}, err
	}
	var b Budget
	if err := json.Unmarshal(raw, &b); err != nil {
		return Budget{}, fmt.Errorf("load: %s: %w", path, err)
	}
	if err := b.validate(path); err != nil {
		return Budget{}, err
	}
	return b, nil
}

// ReadComputerBudget loads the file's computer row.
func ReadComputerBudget(path string) (Budget, error) {
	b, err := ReadBudget(path)
	if err != nil {
		return Budget{}, err
	}
	if b.Computer == nil {
		return Budget{}, fmt.Errorf("load: %s: no computer row", path)
	}
	if err := b.Computer.validate(path); err != nil {
		return Budget{}, err
	}
	return *b.Computer, nil
}

// validate reports whether the row has the fields a check needs.
func (b Budget) validate(path string) error {
	if b.Tolerance <= 0 || b.Tolerance >= 1 || b.Runs < 1 || b.Workload.Conversations < 1 || b.Workload.Turns < 1 || b.Reference == "" {
		return fmt.Errorf("load: %s: tolerance must be in (0, 1), runs at least 1, the workload and the reference set", path)
	}
	return nil
}

// Median is the counted runs' median per-turn numbers, as one Metrics to
// Check; it is not Counted when no run was.
func Median(runs []Metrics) Metrics {
	var st, tx, rt []float64
	for _, m := range runs {
		if m.Counted {
			st, tx, rt = append(st, m.Statements), append(tx, m.Transactions), append(rt, m.RoundTrips)
		}
	}
	return Metrics{Counted: len(st) > 0, Statements: SpreadOf(st).Median,
		Transactions: SpreadOf(tx).Median, RoundTrips: SpreadOf(rt).Median}
}

// Paired is the median per-turn difference of HEAD's runs over the
// reference's, each run of HEAD taken with the reference run made at the
// same time; a pair is left out unless both were counted.
func Paired(head, ref []Metrics) Metrics {
	var st, tx, rt []float64
	for i := range min(len(head), len(ref)) {
		h, r := head[i], ref[i]
		if h.Counted && r.Counted {
			st, tx, rt = append(st, h.Statements-r.Statements), append(tx, h.Transactions-r.Transactions),
				append(rt, h.RoundTrips-r.RoundTrips)
		}
	}
	return Metrics{Counted: len(st) > 0, Statements: SpreadOf(st).Median,
		Transactions: SpreadOf(tx).Median, RoundTrips: SpreadOf(rt).Median}
}

// Reading is HEAD's per-turn numbers as the reference's tree would read
// on an idle host: the recorded numbers plus the paired difference d.
func (b Budget) Reading(d Metrics) Metrics {
	p := b.PerTurn
	return Metrics{Counted: d.Counted, Statements: p.Statements + d.Statements,
		Transactions: p.Transactions + d.Transactions, RoundTrips: p.RoundTrips + d.RoundTrips}
}

// Load is the budget's workload.
func (b Budget) Load() Workload {
	w := b.Workload
	return Workload{Conversations: w.Conversations, Turns: w.Turns, ToolEvery: w.ToolEvery, Serial: w.Serial,
		Computer: w.Computer,
		Pacing: Pacing{TTFT: time.Duration(w.TTFTMs) * time.Millisecond,
			Interval: time.Duration(w.IntervalMs) * time.Millisecond, Chunks: w.Chunks}}
}

// Check compares a counted reading with the budget: over lists the numbers
// above it by more than the tolerance, under those below it by more.
func (b Budget) Check(m Metrics) (over, under []string) {
	if !m.Counted {
		return []string{"the run was not counted"}, nil
	}
	for _, c := range []struct {
		name          string
		got, recorded float64
	}{
		{"statements", m.Statements, b.PerTurn.Statements},
		{"transactions", m.Transactions, b.PerTurn.Transactions},
		{"round trips", m.RoundTrips, b.PerTurn.RoundTrips},
	} {
		line := fmt.Sprintf("%s per turn %.1f, recorded %.1f ±%.0f%%", c.name, c.got, c.recorded, 100*b.Tolerance)
		switch {
		case c.got > c.recorded*(1+b.Tolerance):
			over = append(over, line)
		case c.got < c.recorded*(1-b.Tolerance):
			under = append(under, line+": re-record load/budget.json")
		}
	}
	return over, under
}
