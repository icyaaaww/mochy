package load

import (
	"fmt"
	"strings"
	"testing"
)

// cleanLedger is the ledger a plan produces when nothing goes wrong: one
// completed row per charge, every branch's trees and the hours summing
// them, a writer key whose generation rises by 2 per request.
func cleanLedger(plan Plan) Ledger {
	l := Ledger{Trees: map[string]Rollup{}, Leases: map[string]int64{}}
	n := 0
	for _, b := range sortedKeys(plan) {
		key, gen := "branch:"+b, int64(0)
		for _, c := range plan[b] {
			n++
			gen += 2
			l.Usage = append(l.Usage, UsageRow{Request: fmt.Sprintf("req-%d", n), Tree: "t-" + b, Branch: b, LeaseKey: key,
				LeaseGen: gen, Status: "completed", Known: true, Input: c.Input, Output: c.Output})
		}
		l.Leases[key] = gen
	}
	for _, r := range l.Usage {
		t := l.Trees[r.Tree]
		t.Completed, t.Input, t.Output = t.Completed+1, t.Input+r.Input, t.Output+r.Output
		l.Trees[r.Tree] = t
	}
	l.Hours = sumRows(l.Usage)
	return l
}

func testPlan() Plan {
	return Plan{"a": {{1000, 10}, {1001, 11}, {1002, 12}}, "b": {{2000, 20}, {2001, 21}}}
}

func wantProblem(t *testing.T, got []string, sub string) {
	t.Helper()
	for _, g := range got {
		if strings.Contains(g, sub) {
			return
		}
	}
	t.Fatalf("no problem mentions %q in %q", sub, got)
}

func TestCheckLedgerCleanRunPasses(t *testing.T) {
	if got := CheckLedger(testPlan(), cleanLedger(testPlan())); len(got) != 0 {
		t.Fatalf("a clean ledger has problems: %q", got)
	}
}

// Each fault is one way the ledger can disagree with the plan; the gate that
// owns it must name it.
func TestCheckLedgerFaults(t *testing.T) {
	tests := []struct {
		name   string
		break_ func(l *Ledger)
		want   string
	}{
		{"a charge counted twice", func(l *Ledger) {
			dup := l.Usage[0]
			dup.Request, dup.LeaseGen = "req-dup", dup.LeaseGen+1
			l.Usage = append(l.Usage, dup)
		}, "extra"},
		{"a charge missing", func(l *Ledger) { l.Usage = l.Usage[1:] }, "missing"},
		{"another reply's charge", func(l *Ledger) { l.Usage[0].Input++ }, "missing"},
		{"a row on a branch with no session", func(l *Ledger) { l.Usage[0].Branch = "ghost" }, "no session has this branch"},
		{"a request left open", func(l *Ledger) { l.Usage[1].Status = "open" }, "open"},
		{"a request interrupted", func(l *Ledger) { l.Usage[1].Status = "interrupted" }, "interrupted"},
		{"a request failed", func(l *Ledger) { l.Usage[1].Status = "failed" }, "failed"},
		{"completed without usage", func(l *Ledger) { l.Usage[1].Known = false }, "completed without usage"},
		{"a tree view applied twice", func(l *Ledger) {
			t := l.Trees["t-a"]
			t.Completed, t.Input = t.Completed*2, t.Input*2
			l.Trees["t-a"] = t
		}, "usage_tree t-a"},
		{"a tree view that never got its rows", func(l *Ledger) { delete(l.Trees, "t-b") }, "usage_tree t-b"},
		{"a view for a tree with no rows", func(l *Ledger) { l.Trees["t-x"] = Rollup{Completed: 1} }, "usage_tree t-x"},
		{"the hourly view applied twice", func(l *Ledger) { l.Hours.Output *= 2 }, "usage_owner_hourly"},
		{"a generation back within a lease key", func(l *Ledger) { l.Usage[2].LeaseGen = 1 }, "after one under gen"},
		{"a lease row below an attempt's generation", func(l *Ledger) { l.Leases["branch:a"] = 1 }, "below gen"},
		{"a fall the sampler saw", func(l *Ledger) { l.GenFalls = []string{"lease k: gen fell from 4 to 1"} }, "fell from 4 to 1"},
		{"a run that never ended", func(l *Ledger) { l.Runs, l.Unended = 5, 2 }, "2 of 5 runs never ended"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := cleanLedger(testPlan())
			tt.break_(&l)
			wantProblem(t, CheckLedger(testPlan(), l), tt.want)
		})
	}
}

// Two branches' rows may interleave in any order, and equal charges on two
// branches are no fault: only each branch's own rows, in their own order,
// are held to the plan.
func TestCheckLedgerIgnoresInterleaving(t *testing.T) {
	p := Plan{"a": {{5, 1}, {5, 1}}, "b": {{5, 1}}}
	l := cleanLedger(p) // rows: a, a, b
	l.Usage = []UsageRow{l.Usage[2], l.Usage[0], l.Usage[1]}
	if got := CheckLedger(p, l); len(got) != 0 {
		t.Fatalf("interleaved rows: %q", got)
	}
}

func TestCheckLedgerReportsAreCapped(t *testing.T) {
	p := Plan{}
	for i := range 30 {
		p[fmt.Sprintf("b%02d", i)] = []Charge{{int64(i), 1}}
	}
	got := checkCharges(p, nil)
	if len(got) != 9 || !strings.Contains(got[8], "and 22 more") {
		t.Fatalf("%d lines for 30 faults, last %q", len(got), got[len(got)-1])
	}
}

// Many falls seen by the sampler must not push out what the usage rows say
// about the same fault.
func TestCheckLedgerKeepsBothKindsOfGenFault(t *testing.T) {
	l := cleanLedger(testPlan())
	for i := range 20 {
		l.GenFalls = append(l.GenFalls, fmt.Sprintf("lease k%d: gen fell from 2 to 1", i))
	}
	l.Usage[2].LeaseGen = 1
	got := CheckLedger(testPlan(), l)
	wantProblem(t, got, "fell from 2 to 1")
	wantProblem(t, got, "after one under gen")
}

func TestDiffCharges(t *testing.T) {
	missing, extra := diffCharges([]Charge{{1, 1}, {2, 2}, {2, 2}}, []Charge{{2, 2}, {3, 3}})
	if fmt.Sprint(missing) != "[{1 1} {2 2}]" || fmt.Sprint(extra) != "[{3 3}]" {
		t.Fatalf("missing %v extra %v", missing, extra)
	}
}

func TestGensFollowsTheGenerationOfEachKey(t *testing.T) {
	tests := []struct {
		name  string
		reads []map[string]int64
		falls int
	}{
		{"rises and holds", []map[string]int64{{"k": 1}, {"k": 1}, {"k": 3}}, 0},
		{"a fall", []map[string]int64{{"k": 4}, {"k": 1}}, 1},
		{"a key forgotten, then back from 1", []map[string]int64{{"k": 4}, {}, {"k": 1}}, 0},
		{"a fall of one key among others", []map[string]int64{{"a": 2, "b": 5}, {"a": 3, "b": 4}}, 1},
		{"a key that appears late", []map[string]int64{{"a": 2}, {"a": 2, "b": 1}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var g Gens
			for _, r := range tt.reads {
				g.Observe(r)
			}
			if len(g.Falls) != tt.falls {
				t.Fatalf("falls %q, want %d", g.Falls, tt.falls)
			}
		})
	}
}
