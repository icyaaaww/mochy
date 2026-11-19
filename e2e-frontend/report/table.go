package report

import (
	"fmt"
	"io"
	"strings"
)

// OldMode is the mode of a report run against the old server.
const OldMode = "old"

// Classes of a flow across modes. A new-server failure is a new-server problem only when
// the old server passes the same flow.
const (
	Regression = "new-server regression" // fails or is flaky on some new-server mode, passes on old
	Both       = "fails on both"         // fails on some new-server mode and does not pass on old
	NoBaseline = "no old baseline"       // fails on some new-server mode, old did not run it
	OldOnly    = "fails on old only"     // passes on every new-server mode, not on old
	OK         = "ok"
)

// Row is one flow's status in each mode ("" when the mode did not run it).
type Row struct {
	Flow   string            `json:"flow"`
	Status map[string]string `json:"status"`
	Class  string            `json:"class"`
}

// Table sets reports side by side, flows in first-seen order. Modes are
// the reports' modes in the order given.
type Table struct {
	Modes []string `json:"modes"`
	Rows  []Row    `json:"rows"`
}

// Compare builds the table; the report whose Mode is OldMode is the
// baseline for every other one.
func Compare(reports []Report) Table {
	var t Table
	index := map[string]int{}
	for _, r := range reports {
		t.Modes = append(t.Modes, r.Mode)
		for _, f := range r.Flows {
			i, ok := index[f.Name]
			if !ok {
				i = len(t.Rows)
				index[f.Name] = i
				t.Rows = append(t.Rows, Row{Flow: f.Name, Status: map[string]string{}})
			}
			t.Rows[i].Status[r.Mode] = f.Status
		}
	}
	for i := range t.Rows {
		t.Rows[i].Class = classify(t.Rows[i].Status)
	}
	return t
}

func classify(status map[string]string) string {
	newFailing := false
	for mode, s := range status {
		if mode != OldMode && s != Pass {
			newFailing = true
		}
	}
	old, ran := status[OldMode]
	switch {
	case newFailing && !ran:
		return NoBaseline
	case newFailing && old == Pass:
		return Regression
	case newFailing:
		return Both
	case ran && old != Pass:
		return OldOnly
	}
	return OK
}

// Print writes the regressions, the flows failing on both, those with no
// baseline, and then every flow by mode.
func (t Table) Print(w io.Writer) {
	for _, class := range []string{Regression, Both, NoBaseline, OldOnly} {
		var names []string
		for _, r := range t.Rows {
			if r.Class == class {
				names = append(names, r.Flow)
			}
		}
		if len(names) == 0 {
			names = []string{"none"}
		}
		fmt.Fprintf(w, "%-18s %s\n", class+":", strings.Join(names, ", "))
	}
	fmt.Fprintf(w, "\n%-22s", "flow")
	for _, m := range t.Modes {
		fmt.Fprintf(w, " %-7s", m)
	}
	fmt.Fprintln(w, " class")
	for _, r := range t.Rows {
		fmt.Fprintf(w, "%-22s", r.Flow)
		for _, m := range t.Modes {
			s := r.Status[m]
			if s == "" {
				s = "-"
			}
			fmt.Fprintf(w, " %-7s", s)
		}
		fmt.Fprintln(w, " "+r.Class)
	}
}
