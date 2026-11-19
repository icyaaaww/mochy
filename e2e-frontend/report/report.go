package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mochyai/e2efrontend/owner"
)

// Flow statuses.
const (
	Pass  = "pass"
	Fail  = "fail"
	Flaky = "flaky" // passed in some runs and failed in others
)

// Report is .cache/report.json.
type Report struct {
	Frontend any          `json:"frontend"` // the original checkout before and after
	Mode     string       `json:"mode"`
	Only     string       `json:"only,omitempty"` // the -only flows; empty: every flow of the mode
	Server   Server       `json:"server"`
	Runs     int          `json:"runs"`
	Stacks   []Stack      `json:"stacks"` // one per run
	Flows    []FlowReport `json:"flows"`
}

// FlowReport is one flow over every run.
type FlowReport struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	// Owner answers for the first failure: a rejected event, else a failed
	// phase-3 request, else the failed step's route, else a failed route
	// outside phase 3.
	Owner    *owner.Owner `json:"owner,omitempty"`
	Outcomes []Outcome    `json:"outcomes"` // one per run
	Findings []Finding    `json:"findings"`
}

// Outcome is one run of a flow.
type Outcome struct {
	Passed     bool   `json:"passed"`
	FailedStep string `json:"failed_step,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Finding is one piece of evidence with its owner.
type Finding struct {
	Run    int         `json:"run"`  // 1-based
	Kind   string      `json:"kind"` // request, event, console, page_error
	Detail string      `json:"detail"`
	Owner  owner.Owner `json:"owner"`
}

// Stack is one run's servers: each instance's log and, behind the proxy,
// how many requests it served.
type Stack struct {
	Logs   map[string]string `json:"logs"`
	Hits   map[string]int64  `json:"hits,omitempty"`
	Access string            `json:"access,omitempty"` // the proxy's access log
	// Races are the data race reports each instance's log held once the
	// stack had stopped (the new server is built with -race; the old server is not).
	Races map[string][]string `json:"races,omitempty"`
}

// RaceFindings names every instance of every run whose log held a data
// race report, with the first lines of the first report.
func (r Report) RaceFindings() []string {
	var out []string
	for i, s := range r.Stacks {
		for name, found := range s.Races {
			if len(found) == 0 {
				continue
			}
			lines := strings.Split(found[0], "\n")
			head := strings.Join(lines[:min(3, len(lines))], " | ")
			out = append(out, fmt.Sprintf("%s run %d %s: %d data race report(s), first: %s", r.Mode, i+1, name, len(found), head))
		}
	}
	slices.Sort(out)
	return out
}

// Server is the backend a report ran against.
type Server struct {
	Name   string `json:"name"` // new or old
	Source string `json:"source"`
	Commit string `json:"commit"`
	Dirty  bool   `json:"dirty,omitempty"` // the checkout had uncommitted changes
}

// Build merges runs (in run order) into a report.
func Build(frontend any, runs []Run) Report {
	rep := Report{Frontend: frontend, Runs: len(runs)}
	index := map[string]int{}
	for i, run := range runs {
		for _, f := range run.Flows {
			j, ok := index[f.Name]
			if !ok {
				j = len(rep.Flows)
				index[f.Name] = j
				rep.Flows = append(rep.Flows, FlowReport{Name: f.Name, Findings: []Finding{}})
			}
			fr := &rep.Flows[j]
			fr.Outcomes = append(fr.Outcomes, Outcome{Passed: f.Passed, FailedStep: f.FailedStep, Error: f.Error})
			fr.Findings = append(fr.Findings, findings(i+1, f)...)
			if !f.Passed && fr.Owner == nil {
				o := blame(f)
				fr.Owner = &o
			}
		}
	}
	for i := range rep.Flows {
		rep.Flows[i].Status = status(rep.Flows[i].Outcomes, len(runs))
	}
	return rep
}

func status(outs []Outcome, runs int) string {
	passed := 0
	for _, o := range outs {
		if o.Passed {
			passed++
		}
	}
	switch {
	case passed == runs:
		return Pass
	case passed == 0:
		return Fail
	}
	return Flaky
}

func findings(run int, f Flow) []Finding {
	var out []Finding
	for _, r := range f.Requests {
		d := fmt.Sprintf("%s %s -> %d", r.Method, r.Path, r.Status)
		if r.Failure != "" {
			d += " (" + r.Failure + ")"
		}
		if r.Body != "" {
			d += ": " + r.Body
		}
		if r.Expected {
			d += " [expected]"
		}
		out = append(out, Finding{Run: run, Kind: "request", Detail: d, Owner: owner.ForRequest(r.Method, r.Path)})
	}
	for _, e := range f.Rejected {
		out = append(out, Finding{Run: run, Kind: "event", Detail: e.Type + " " + e.Sample, Owner: owner.ForEvent(e.Stream, e.Type)})
	}
	for _, c := range f.Console {
		out = append(out, Finding{Run: run, Kind: "console", Detail: c.Type + ": " + c.Text, Owner: owner.Owner{Package: owner.Unassigned}})
	}
	for _, p := range f.PageErrors {
		out = append(out, Finding{Run: run, Kind: "page_error", Detail: p, Owner: owner.Owner{Package: owner.Unassigned}})
	}
	return out
}

func blame(f Flow) owner.Owner {
	for _, e := range f.Rejected {
		if o := owner.ForEvent(e.Stream, e.Type); o.Package != owner.Unassigned {
			return o
		}
	}
	var outside *owner.Owner
	for _, r := range f.Requests {
		if r.Expected {
			continue
		}
		o := owner.ForRequest(r.Method, r.Path)
		if o.Package != owner.Unassigned && !o.Outside() {
			return o
		}
		if outside == nil && o.Outside() {
			outside = &o
		}
	}
	// A route outside phase 3 fails on every page (the frontend polls it),
	// so it is blamed only when the failed step names no route of its own.
	if method, path, ok := strings.Cut(f.Route, " "); ok {
		return owner.ForRequest(method, path)
	}
	if outside != nil {
		return *outside
	}
	return owner.Owner{Package: owner.Unassigned}
}

// Write stores rep as indented JSON at path.
func Write(path string, rep Report) error {
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

// Read loads a report written by Write.
func Read(path string) (Report, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Report{}, err
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return Report{}, fmt.Errorf("report: %s: %w", path, err)
	}
	return r, nil
}

// Failed counts the flows that did not pass in every run.
func (r Report) Failed() int {
	n := 0
	for _, f := range r.Flows {
		if f.Status != Pass {
			n++
		}
	}
	return n
}

// Summary prints one line per flow and the blamed owner of each failure.
func Summary(w io.Writer, rep Report) {
	for _, f := range rep.Flows {
		line := fmt.Sprintf("%-6s %-18s", f.Status, f.Name)
		if f.Status != Pass {
			for _, o := range f.Outcomes {
				if !o.Passed {
					line += fmt.Sprintf(" step %q: %s", o.FailedStep, firstLine(o.Error))
					break
				}
			}
			if f.Owner != nil {
				line += " -> " + ownerText(*f.Owner)
			}
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "%d of %d flows not passing over %d runs\n", rep.Failed(), len(rep.Flows), rep.Runs)
}

func ownerText(o owner.Owner) string {
	s := o.Package
	if o.Domain != "" {
		s += " (" + o.Domain + ")"
	}
	if o.Outside() {
		s += " [outside phase 3: " + o.Backlog + "]"
	}
	return s
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}
