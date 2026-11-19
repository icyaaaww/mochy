package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func needNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
}

// runNode runs a script with the driver directory in DRIVER and returns
// its stdout.
func runNode(t *testing.T, script string) []byte {
	t.Helper()
	needNode(t)
	driver, err := filepath.Abs("driver")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "script.cjs")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", file)
	cmd.Env = append(os.Environ(), "DRIVER="+driver)
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = ee.Stderr
		}
		t.Fatalf("node: %v\n%s", err, stderr)
	}
	return out
}

// What counts as an error a flow did not declare: a request answered 4xx/5xx
// or failed (status 0) that no declaration covers, a rejected stream event,
// and a page error. Declarations match method, path, status and, for a
// failed request, its error text.
func TestRecorderUndeclared(t *testing.T) {
	out := runNode(t, `'use strict'
const { Recorder } = require(process.env.DRIVER + '/harness.cjs')
const rec = new Recorder([
  { method: 'GET', path: '/api/v1/machines', status: 404, why: 'x' },
  { method: 'GET', path: '/api/v1/events', status: 0, failure: 'net::ERR_INCOMPLETE_CHUNKED_ENCODING', why: 'x' },
])
const handlers = {}
const page = { on(ev, fn) { handlers[ev] = fn } }
rec.attach(page)
const req = (method, path) => ({ method: () => method, url: () => 'http://h' + path, failure: () => null })
const res = (method, path, status) => { const q = req(method, path); return { status: () => status, url: () => q.url(), request: () => q, headers: () => ({}), text: async () => '' } }
const fail = (method, path, text) => ({ method: () => method, url: () => 'http://h' + path, failure: () => ({ errorText: text }) })
;(async () => {
  handlers.response(res('GET', '/api/v1/machines', 404))   // declared
  handlers.response(res('GET', '/api/v1/models', 200))     // fine
  handlers.response(res('GET', '/api/v1/x', 302))          // fine
  handlers.response(res('GET', '/api/v1/models', 500))     // undeclared status
  handlers.response(res('GET', '/api/v1/machines', 500))   // declared path, other status
  handlers.response(res('POST', '/api/v1/machines', 404))  // declared path, other method
  handlers.response(res('GET', '/api/v1/machines/extra', 404)) // longer than the declared path
  handlers.response(res('GET', '/x/api/v1/machines', 404))     // the declared path behind a prefix
  handlers.response(res('GET', '/api/v1/models', 400))         // the first status that counts
  handlers.requestfailed(fail('GET', '/api/v1/events', 'net::ERR_INCOMPLETE_CHUNKED_ENCODING')) // declared
  handlers.requestfailed(fail('GET', '/api/v1/events', 'net::ERR_CONNECTION_RESET'))            // other failure text
  handlers.requestfailed(fail('GET', '/api/v1/other', 'net::ERR_INCOMPLETE_CHUNKED_ENCODING'))  // other path
  handlers.requestfailed(fail('GET', '/api/v1/events', 'net::ERR_ABORTED'))                     // the page's own abort
  handlers.console({ type: () => 'warning', text: () => '[AG-UI SSE] Ignore invalid payload: bad {"type":"FOO_BAR"}' })
  handlers.pageerror(new Error('boom'))
  await rec.settle()
  console.log(JSON.stringify(rec.undeclared()))
})()
`)
	var got []string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	want := []string{
		"GET /api/v1/models -> 500",
		"GET /api/v1/machines -> 500",
		"POST /api/v1/machines -> 404",
		"GET /api/v1/machines/extra -> 404",
		"GET /x/api/v1/machines -> 404",
		"GET /api/v1/models -> 400",
		"GET /api/v1/events -> net::ERR_CONNECTION_RESET",
		"GET /api/v1/other -> net::ERR_INCOMPLETE_CHUNKED_ENCODING",
		`rejected event FOO_BAR: bad {"type":"FOO_BAR"}`,
		"page error: Error: boom",
	}
	// The order of the response entries follows when each body was read.
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("undeclared:\n got %q\nwant %q", got, want)
	}
}

// With E2E_CAPTURE=1 the page gets a binding and an init script that report
// stream chunks. attach resolves only once both are in place: a page that
// navigates before them runs the init script's fetch wrapper against a
// binding that does not exist yet, a page error that fails the flow.
func TestAttachWaitsForTheCaptureHooks(t *testing.T) {
	t.Setenv("E2E_CAPTURE", "1")
	out := runNode(t, `'use strict'
const { Recorder } = require(process.env.DRIVER + '/harness.cjs')
const done = []
const later = (name) => new Promise((r) => setImmediate(() => { done.push(name); r() }))
const page = { on() {}, exposeFunction: () => later('binding'), addInitScript: () => later('init script') }
new Recorder().attach(page).then(() => console.log(JSON.stringify(done)))
`)
	var got []string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	if !reflect.DeepEqual(got, []string{"binding", "init script"}) {
		t.Errorf("hooks in place when attach resolved: %q, want the binding, then the init script", got)
	}
}

// The driver fails a flow whose page saw an undeclared error, even when
// every step passed, and lets a declared one through. A response whose body
// is read after the flow's last step still counts (api-500-late-body).
func TestDriverGateFailsUndeclaredErrors(t *testing.T) {
	tests := []struct {
		mode     string
		passed   bool
		wantStep string
		wantErr  string
	}{
		{"pass", true, "", ""},
		{"api-declared-404", true, "", ""},
		{"api-500", false, "no undeclared errors", "GET /api/v1/models -> 500"},
		{"api-500-late-body", false, "no undeclared errors", "GET /api/v1/models -> 500"},
		{"page-error", false, "no undeclared errors", "page error: Error: boom"},
	}
	for _, tc := range tests {
		t.Run(tc.mode, func(t *testing.T) {
			dir := runFakeDriver(t, tc.mode)
			raw, err := os.ReadFile(filepath.Join(dir, "driver.json"))
			if err != nil {
				t.Fatal(err)
			}
			var run struct {
				Flows []struct {
					Passed     bool   `json:"passed"`
					FailedStep string `json:"failed_step"`
					Error      string `json:"error"`
				}
			}
			if err := json.Unmarshal(raw, &run); err != nil || len(run.Flows) != 1 {
				t.Fatalf("driver.json %s: %v", raw, err)
			}
			f := run.Flows[0]
			if f.Passed != tc.passed || f.FailedStep != tc.wantStep || !strings.Contains(f.Error, tc.wantErr) {
				t.Errorf("passed %v step %q error %q, want passed %v step %q error containing %q",
					f.Passed, f.FailedStep, f.Error, tc.passed, tc.wantStep, tc.wantErr)
			}
		})
	}
}

// pinnedErrors is every error declaration the flows carry, as
// "flow|METHOD path status[ failure]" ("*" is the baseline every flow gets).
// The list may only shrink: a declaration that is not here fails the test,
// so adding one means editing this list in the same change, where a
// reviewer sees it, and a declaration removed from the flows has to leave
// the list too. Each needs a why of its own in the flows.
var pinnedErrors = []string{
	"*|GET /api/v1/machines 404",
	"delete|GET /api/v1/sessions/[^/]+/tasks 404",
	"long-mixed-session|GET /api/v1/sessions/[^/]+/events 404",
	"offline-mid-stream|GET /api/v1/.* 0 net::ERR_INTERNET_DISCONNECTED",
	"chaos-kill-holder|GET /api/v1/preferences/events 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
	"chaos-kill-holder|GET /api/v1/sessions/activity/events 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
	"chaos-kill-holder|POST /api/v1/chat 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
	"chaos-kill-peer|GET /api/v1/preferences/events 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
	"chaos-kill-peer|GET /api/v1/sessions/activity/events 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
	"chaos-term-holder|POST /api/v1/chat 0 net::ERR_INCOMPLETE_CHUNKED_ENCODING",
}

func TestExpectedErrorsOnlyShrink(t *testing.T) {
	out := runNode(t, `'use strict'
const { BASELINE_ERRORS } = require(process.env.DRIVER + '/harness.cjs')
const flows = require(process.env.DRIVER + '/flows.cjs')
const all = BASELINE_ERRORS.map((e) => ['*', e]).concat(flows.flatMap((f) => (f.expectedErrors || []).map((e) => [f.name, e])))
console.log(JSON.stringify(all.map(([flow, e]) => ({ key: flow + '|' + e.method + ' ' + e.path + ' ' + e.status + (e.failure ? ' ' + e.failure : ''), why: e.why || '' }))))
`)
	var decl []struct{ Key, Why string }
	if err := json.Unmarshal(out, &decl); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	var keys []string
	seen := map[string]bool{}
	for _, d := range decl {
		keys = append(keys, d.Key)
		if seen[d.Key] {
			t.Errorf("%s is declared more than once", d.Key)
		}
		seen[d.Key] = true
		if strings.TrimSpace(d.Why) == "" {
			t.Errorf("%s has no why: every declaration says why the error is expected", d.Key)
		}
	}
	slices.Sort(keys)
	pinned := slices.Clone(pinnedErrors)
	slices.Sort(pinned)
	for _, k := range keys {
		if !slices.Contains(pinned, k) {
			t.Errorf("%s is declared but not pinned: the allow-list may only shrink", k)
		}
	}
	for _, k := range pinned {
		if !slices.Contains(keys, k) {
			t.Errorf("%s is pinned but no longer declared: drop it from pinnedErrors", k)
		}
	}
}
