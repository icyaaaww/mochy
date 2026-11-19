package report

import (
	"bytes"
	"strings"
	"testing"
)

func flow(name string, passed bool, mods ...func(*Flow)) Flow {
	f := Flow{Name: name, Passed: passed}
	if !passed {
		f.FailedStep, f.Error = "a step", "boom"
	}
	for _, m := range mods {
		m(&f)
	}
	return f
}

// A data race report in any instance's log of any run is named with the run
// and the instance; logs without one add nothing.
func TestRaceFindingsNameRunAndInstance(t *testing.T) {
	rep := Report{Mode: "multi", Stacks: []Stack{
		{Logs: map[string]string{"i1": "a.log", "i2": "b.log"}},
		{Races: map[string][]string{"i2": {"WARNING: DATA RACE\nWrite at 0x1 by goroutine 7:\n  main.f()\n  more", "WARNING: DATA RACE"}}},
	}}
	got := rep.RaceFindings()
	want := "multi run 2 i2: 2 data race report(s), first: WARNING: DATA RACE | Write at 0x1 by goroutine 7: |   main.f()"
	if len(got) != 1 || got[0] != want {
		t.Errorf("findings %q, want [%q]", got, want)
	}
	if got := (Report{Stacks: []Stack{{}}}).RaceFindings(); len(got) != 0 {
		t.Errorf("no races reported: findings %q", got)
	}
	if got := (Report{Stacks: []Stack{{Races: map[string][]string{"i1": {}}}}}).RaceFindings(); len(got) != 0 {
		t.Errorf("empty race report: findings %q", got)
	}
}

func TestBuildStatusOverRuns(t *testing.T) {
	runs := []Run{
		{Flows: []Flow{flow("a", true), flow("b", false), flow("c", true)}},
		{Flows: []Flow{flow("a", true), flow("b", false), flow("c", false)}},
	}
	rep := Build(nil, runs)
	want := map[string]string{"a": Pass, "b": Fail, "c": Flaky}
	if len(rep.Flows) != 3 || rep.Runs != 2 {
		t.Fatalf("flows %d runs %d", len(rep.Flows), rep.Runs)
	}
	for _, f := range rep.Flows {
		if f.Status != want[f.Name] {
			t.Errorf("%s: status %s, want %s", f.Name, f.Status, want[f.Name])
		}
		if len(f.Outcomes) != 2 {
			t.Errorf("%s: %d outcomes", f.Name, len(f.Outcomes))
		}
	}
	if rep.Failed() != 2 {
		t.Errorf("Failed() = %d, want 2", rep.Failed())
	}
}

func TestBlame(t *testing.T) {
	tasks := Request{Method: "GET", Path: "/api/v1/sessions/s1/tasks", Status: 404}
	cases := []struct {
		name string
		f    Flow
		pkg  string
	}{
		{"rejected event first", flow("x", false, func(f *Flow) {
			f.Rejected = []Event{{Type: "TEXT_MESSAGE_CONTENT", Sample: "{}"}}
			f.Requests = []Request{{Method: "POST", Path: "/api/v1/chat", Status: 500}}
		}), "host/compat/stream"},
		{"phase-3 request over an outside one", flow("x", false, func(f *Flow) {
			f.Requests = []Request{tasks, {Method: "PUT", Path: "/api/v1/preferences", Status: 500}}
		}), "host/compat/prefs"},
		{"step route over an outside request", flow("x", false, func(f *Flow) {
			f.Requests = []Request{tasks}
			f.Route = "GET /api/v1/providers"
		}), "host/compat/models"},
		{"outside request when no route", flow("x", false, func(f *Flow) {
			f.Requests = []Request{tasks}
		}), "tasks"},
		{"expected status is never blamed", flow("x", false, func(f *Flow) {
			f.Requests = []Request{{Method: "GET", Path: "/api/v1/sessions/s1", Status: 404, Expected: true}}
			f.Route = "DELETE /api/v1/sessions/x"
		}), "host/compat/sessions"},
		{"nothing to go on", flow("x", false), "unassigned"},
	}
	for _, c := range cases {
		rep := Build(nil, []Run{{Flows: []Flow{c.f}}})
		got := rep.Flows[0].Owner
		if got == nil || got.Package != c.pkg {
			t.Errorf("%s: owner %+v, want %s", c.name, got, c.pkg)
		}
	}
}

func TestFindingsKeepEveryFailure(t *testing.T) {
	f := flow("x", true, func(f *Flow) {
		f.Requests = []Request{{Method: "GET", Path: "/api/v1/sessions/s1/tasks", Status: 404, Body: "not found"}}
		f.Console = []Console{{Type: "error", Text: "oops"}}
		f.PageErrors = []string{"TypeError: x"}
	})
	rep := Build(nil, []Run{{Flows: []Flow{f}}})
	fr := rep.Flows[0]
	if fr.Status != Pass || fr.Owner != nil {
		t.Fatalf("a passing flow: status %s owner %+v", fr.Status, fr.Owner)
	}
	kinds := map[string]bool{}
	for _, x := range fr.Findings {
		kinds[x.Kind] = true
		if x.Kind == "request" && (x.Owner.Backlog != "MP-34" || !strings.Contains(x.Detail, "not found")) {
			t.Errorf("request finding %+v", x)
		}
	}
	for _, k := range []string{"request", "console", "page_error"} {
		if !kinds[k] {
			t.Errorf("no %s finding in %+v", k, fr.Findings)
		}
	}
}

func TestSummaryNamesOwner(t *testing.T) {
	rep := Build(nil, []Run{{Flows: []Flow{flow("p", false, func(f *Flow) { f.Route = "GET /api/v1/providers" })}}})
	var b bytes.Buffer
	Summary(&b, rep)
	if !strings.Contains(b.String(), "host/compat/models") || !strings.Contains(b.String(), "1 of 1 flows") {
		t.Errorf("summary:\n%s", b.String())
	}
}
