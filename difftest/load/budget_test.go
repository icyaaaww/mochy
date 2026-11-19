package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The committed budget parses and its workload is the default make load
// workload at the budget's number of conversations, sent one after another.
func TestBudgetFile(t *testing.T) {
	b, err := ReadBudget("budget.json")
	if err != nil {
		t.Fatal(err)
	}
	want := workload(b.Workload.Conversations)
	want.Serial = true
	if got := b.Load(); got != want {
		t.Errorf("budget workload %+v, want make load serially: %+v", got, want)
	}
}

// A number over its recorded value by more than the tolerance fails; one
// under it by more is reported; an uncounted run fails.
func TestBudgetCheck(t *testing.T) {
	b := Budget{Tolerance: 0.05, PerTurn: BudgetPerTurn{Statements: 100, Transactions: 20, RoundTrips: 140}}
	at := Metrics{Counted: true, Statements: 104, Transactions: 19.5, RoundTrips: 146}
	if over, under := b.Check(at); len(over)+len(under) != 0 {
		t.Fatalf("within tolerance: over %q, under %q", over, under)
	}
	tests := []struct {
		name        string
		plant       func(*Metrics)
		over, under string
	}{
		{"statements over", func(m *Metrics) { m.Statements = 106 }, "statements per turn 106.0, recorded 100.0", ""},
		{"transactions over", func(m *Metrics) { m.Transactions = 21.5 }, "transactions per turn 21.5", ""},
		{"round trips over", func(m *Metrics) { m.RoundTrips = 148 }, "round trips per turn 148.0", ""},
		{"statements under", func(m *Metrics) { m.Statements = 90 }, "", "statements per turn 90.0, recorded 100.0 ±5%: re-record"},
		{"not counted", func(m *Metrics) { m.Counted = false }, "not counted", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := at
			tt.plant(&m)
			over, under := b.Check(m)
			if !one(over, tt.over) || !one(under, tt.under) {
				t.Fatalf("over %q (want %q), under %q (want %q)", over, tt.over, under, tt.under)
			}
		})
	}
}

// The median of the counted runs is what is checked: one noisy run
// neither fails nor passes a check alone, and uncounted runs are left out.
func TestMedian(t *testing.T) {
	run := func(st, tx, rt float64) Metrics {
		return Metrics{Counted: true, Statements: st, Transactions: tx, RoundTrips: rt}
	}
	m := Median([]Metrics{run(170, 40, 256), run(190, 45, 290), run(171, 39, 258), {Statements: 999}, run(169, 41, 255), run(150, 30, 220)})
	if !m.Counted || m.Statements != 170 || m.Transactions != 40 || m.RoundTrips != 256 {
		t.Fatalf("median %+v, want 170 statements, 40 transactions, 256 round trips", m)
	}
	b := Budget{Tolerance: 0.05, PerTurn: BudgetPerTurn{Statements: 175, Transactions: 40.5, RoundTrips: 262}}
	if over, _ := b.Check(m); len(over) != 0 {
		t.Fatalf("one run over budget failed the median: %q", over)
	}
	if got := Median([]Metrics{{Statements: 1}}); got.Counted {
		t.Fatalf("no counted run: %+v", got)
	}
	if got := Median(nil); got.Counted {
		t.Fatalf("no run: %+v", got)
	}
}

// HEAD is read as the recorded numbers plus the median of its paired
// differences from the reference: a host that slows both arms alike moves
// no reading, a per-turn increase on HEAD alone does, and a pair with an
// uncounted side is left out.
func TestPairedReading(t *testing.T) {
	run := func(st, tx, rt float64) Metrics {
		return Metrics{Counted: true, Statements: st, Transactions: tx, RoundTrips: rt}
	}
	b := Budget{Tolerance: 0.02, PerTurn: BudgetPerTurn{Statements: 222, Transactions: 53.5, RoundTrips: 332}}
	ref := []Metrics{run(222, 53.5, 332), run(231, 56.5, 347), run(229, 56, 344)} // idle, then loaded
	same := []Metrics{run(222.5, 53.5, 332.5), run(230.5, 56.5, 346), run(229.5, 56, 345)}
	if over, _ := b.Check(b.Reading(Paired(same, ref))); len(over) != 0 {
		t.Fatalf("the reference's own tree under load: over %q", over)
	}
	if got := b.Reading(Paired(same, ref)); got.Statements != 222.5 || got.RoundTrips != 332.5 {
		t.Fatalf("reading %+v, want 222.5 statements, 332.5 round trips", got)
	}
	plus5 := []Metrics{run(227, 54.5, 337), run(236, 57.5, 352), run(234, 57, 349)}
	if over, _ := b.Check(b.Reading(Paired(plus5, ref))); !one(over, "statements per turn 227.0, recorded 222.0") {
		t.Fatalf("five more statements per turn: over %q", over)
	}
	gap := []Metrics{run(222, 53.5, 332), {Statements: 999}, run(222, 53.5, 332)} // pairs 0 and 2: 0 and -7
	if got := Paired(gap, ref); !got.Counted || got.Statements != -3.5 {
		t.Fatalf("a pair with an uncounted side counted: %+v", got)
	}
	if got := Paired([]Metrics{{}}, ref[:1]); got.Counted {
		t.Fatalf("no counted pair: %+v", got)
	}
}

// one reports whether lines is empty for want "", else one line holding want.
func one(lines []string, want string) bool {
	if want == "" {
		return len(lines) == 0
	}
	return len(lines) == 1 && strings.Contains(lines[0], want)
}

// The committed computer row parses, carries the computer workload, and
// has a recorded number there is something to check against.
func TestComputerBudgetFile(t *testing.T) {
	b, err := ReadComputerBudget("budget.json")
	if err != nil {
		t.Fatal(err)
	}
	want := workload(b.Workload.Conversations)
	want.Computer, want.Serial = true, true
	if got := b.Load(); got != want {
		t.Errorf("computer workload %+v, want make load serially with a computer: %+v", got, want)
	}
	if b.PerTurn.Statements <= 0 || b.PerTurn.Transactions <= 0 || b.PerTurn.RoundTrips <= 0 {
		t.Fatalf("computer row unrecorded: %+v", b.PerTurn)
	}
}

// A budget file with no computer row cannot answer for the computer
// workload.
func TestReadComputerBudgetNeedsTheRow(t *testing.T) {
	p := filepath.Join(t.TempDir(), "budget.json")
	body := `{"tolerance": 0.05, "runs": 1, "reference": "HEAD", "workload": {"conversations": 1, "turns": 1}, "per_turn": {}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadComputerBudget(p); err == nil {
		t.Fatal("read a budget with no computer row")
	}
}

func TestReadBudgetRefusesBadFiles(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"broken":       "{",
		"no tolerance": `{"runs": 1, "reference": "HEAD", "workload": {"conversations": 1, "turns": 1}, "per_turn": {}}`,
		"no runs":      `{"tolerance": 0.05, "reference": "HEAD", "workload": {"conversations": 1, "turns": 1}, "per_turn": {}}`,
		"no workload":  `{"tolerance": 0.05, "reference": "HEAD", "runs": 1}`,
		"no reference": `{"tolerance": 0.05, "runs": 1, "workload": {"conversations": 1, "turns": 1}, "per_turn": {}}`,
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadBudget(p); err == nil {
			t.Errorf("%s: read without error", name)
		}
	}
}
