package report

import (
	"encoding/json"
	"fmt"
	"slices"
)

// The commits a release report must come from: the old backend that is the
// baseline (main, #163) and the frontend that is served (eino-flow-ui main,
// #273). Reports that agree with each other on some other commit are not
// the acceptance; moving a pin is a change to these two lines.
const (
	OldCommit      = "9fe5a2dc7d6e002f4911dcac5facbc1bc8b379b2"
	FrontendCommit = "41b42c99ffcc034b883da5031f23c71e5afa1f0c"
)

// MinRuns is the fewest runs a release report may hold: a flow that differs
// between runs is flaky only when there is a second run to differ from.
const MinRuns = 2

// Gate exit codes of the -table comparison.
const (
	GateOK        = 0
	GateFinding   = 1 // a new-server flow fails where old passes, or old never ran it
	GateUnmatched = 2 // the reports cannot be set side by side
)

var releaseModes = []string{OldMode, "sqlite", "multi"}

// Unmatched lists why reports cannot be compared: exactly one old-mode
// report as baseline, one report per mode, every new-server report from the same
// server commit and the baseline from OldCommit, no report from a dirty
// checkout, FrontendCommit built from a clean checkout and served unchanged
// everywhere, every flow of the mode run (no -only) and at least MinRuns runs.
func Unmatched(reports []Report) []string {
	var out []string
	modes, olds := map[string]bool{}, 0
	newCommit := ""
	for _, r := range reports {
		name := r.Mode
		if !slices.Contains(releaseModes, name) {
			out = append(out, fmt.Sprintf("unknown mode %s", name))
			continue
		}
		if modes[name] {
			out = append(out, fmt.Sprintf("two reports of mode %s", name))
		}
		modes[name] = true
		if name == OldMode {
			olds++
			if r.Server.Commit != OldCommit {
				out = append(out, fmt.Sprintf("old ran %s, want the pinned %s", r.Server.Commit, OldCommit))
			}
		} else {
			if newCommit == "" {
				newCommit = r.Server.Commit
			}
			if r.Server.Commit != newCommit {
				out = append(out, fmt.Sprintf("%s ran new-server commit %s, another mode %s", name, r.Server.Commit, newCommit))
			}
		}
		if r.Server.Dirty {
			out = append(out, fmt.Sprintf("%s ran on a dirty checkout of %s", name, r.Server.Commit))
		}
		if r.Only != "" {
			out = append(out, fmt.Sprintf("%s ran only %s", name, r.Only))
		}
		if r.Runs < MinRuns {
			out = append(out, fmt.Sprintf("%s ran %d time(s), want at least %d to tell a flaky flow", name, r.Runs, MinRuns))
		}
		ui := frontendOf(r)
		switch {
		case !ui.Served || !ui.Unchanged:
			out = append(out, fmt.Sprintf("%s did not serve the frontend checkout unchanged", name))
		case !ui.Built:
			out = append(out, fmt.Sprintf("%s served a frontend build it did not make from the checkout (-skip-build)", name))
		case ui.Before.Status != "":
			out = append(out, fmt.Sprintf("%s served a frontend checkout with uncommitted changes", name))
		}
		if ui.Commit != FrontendCommit {
			out = append(out, fmt.Sprintf("%s served frontend %s, want the pinned %s", name, ui.Commit, FrontendCommit))
		}
	}
	if olds != 1 {
		out = append(out, fmt.Sprintf("%d old-mode reports, want 1 as baseline", olds))
	}
	for _, mode := range releaseModes {
		if !modes[mode] {
			out = append(out, fmt.Sprintf("missing mode %s", mode))
		}
	}
	return out
}

// Findings are the flows the gate fails on: new-server regressions and new-server
// failures with no old baseline. A flow failing on old too is a frontend
// or harness issue and only shows in the table.
func (t Table) Findings() []string {
	var out []string
	for _, r := range t.Rows {
		if r.Class == Regression || r.Class == NoBaseline {
			out = append(out, r.Flow+": "+r.Class)
		}
	}
	return out
}

type frontend struct {
	Commit    string `json:"commit"`
	Unchanged bool   `json:"unchanged"`
	Served    bool   `json:"served"`
	Built     bool   `json:"built"` // built by this run from the checkout, not a cached dist
	Before    struct {
		Status string `json:"status"` // git status --porcelain before the run
	} `json:"before"`
}

// frontendOf reads the frontend record main writes into Report.Frontend.
func frontendOf(r Report) frontend {
	var f frontend
	raw, err := json.Marshal(r.Frontend)
	if err != nil || json.Unmarshal(raw, &f) != nil {
		return frontend{} // unreadable: counted as not served
	}
	return f
}
