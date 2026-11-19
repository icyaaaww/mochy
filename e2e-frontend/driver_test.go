package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func exitStatusError(t *testing.T, code int) error {
	t.Helper()
	if code == 0 {
		return nil
	}
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if err == nil {
		t.Fatalf("expected non-zero exit %d", code)
	}
	return err
}

func TestCheckDriverRun(t *testing.T) {
	cases := []struct {
		name    string
		code    int
		nonExit error
		body    string // empty means write no file unless writeEmpty is true
		write   bool
		wantErr string
		wantLen int
	}{
		{
			name:    "normal pass exit 0",
			code:    0,
			write:   true,
			body:    `{"flows":[{"name":"load","passed":true},{"name":"send","passed":true}]}`,
			wantLen: 2,
		},
		{
			name:    "flow assertion failure exit 1",
			code:    1,
			write:   true,
			body:    `{"flows":[{"name":"load","passed":true},{"name":"send","passed":false,"failed_step":"reply","error":"timeout"}]}`,
			wantLen: 2,
		},
		{
			name:    "abnormal exit 2 with partial driver json",
			code:    2,
			write:   true,
			body:    `{"flows":[{"name":"first","passed":true}]}`,
			wantErr: "driver exited abnormally (code 2)",
		},
		{
			name:    "abnormal exit 2 with complete passing driver json",
			code:    2,
			write:   true,
			body:    `{"flows":[{"name":"first","passed":true}]}`,
			wantErr: "driver exited abnormally (code 2)",
		},
		{
			name:    "spawn failure non-exit error",
			nonExit: errors.New("exec: node not found"),
			wantErr: "driver failed",
		},
		{
			name:    "missing driver json on exit 1",
			code:    1,
			write:   false,
			wantErr: "no such file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "driver.json")
			if tc.write {
				if err := os.WriteFile(out, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runErr := tc.nonExit
			if runErr == nil {
				runErr = exitStatusError(t, tc.code)
			}
			got, err := checkDriverRun(out, runErr)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("checkDriverRun error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkDriverRun unexpected error: %v", err)
			}
			if len(got.Flows) != tc.wantLen {
				t.Fatalf("len(Flows) = %d, want %d", len(got.Flows), tc.wantLen)
			}
		})
	}
}

// fakePlaywright stands in for @playwright/test: pages emit the request and
// response events the recorder listens to, and every goto also appends a
// line to FAKE_LOG, the way a server log grows while a flow runs.
const fakePlaywright = `'use strict'
const fs = require('node:fs')
let contextCalls = 0
function makePage(mode) {
  const handlers = {}
  const emit = (ev, arg) => (handlers[ev] || []).forEach((f) => f(arg))
  return {
    on(ev, fn) { (handlers[ev] = handlers[ev] || []).push(fn) },
    url() { return 'http://fake/' },
    async goto() {
      if (process.env.FAKE_LOG) fs.appendFileSync(process.env.FAKE_LOG, 'during the flow\n')
      // A file written while the flow runs: run_test.go points it into the frontend checkout.
      if (process.env.FAKE_TOUCH) fs.writeFileSync(process.env.FAKE_TOUCH, 'changed\n')
      const status = mode === 'fail-step' ? 500 : 200
      // The API response the page sees besides the index: modes pick its path and status.
      const api = { 'fail-step': ['/api/v1/models', 500], 'api-500': ['/api/v1/models', 500], 'api-500-late-body': ['/api/v1/models', 500], 'api-declared-404': ['/api/v1/machines', 404] }[mode] || ['/api/v1/models', 200]
      const q = { method: () => 'GET', url: () => 'http://fake' + api[0], failure: () => null }
      emit('request', q)
      emit('response', { status: () => api[1], url: () => q.url(), request: () => q, headers: () => ({ 'x-e2e-instance': 'i1' }), text: async () => { if (mode === 'api-500-late-body') await new Promise((r) => setImmediate(r)); return 'boom' } })
      if (mode === 'page-error') emit('pageerror', new Error('boom'))
      return { status: () => status }
    },
    request: { async get() { return { status: () => 200, async json() { return { version: 'test' } } } } },
    getByRole() { return { async waitFor() {}, async inputValue() { return 'draft' }, async count() { return 1 } } },
  }
}
const chromium = {
  async launch() {
    return {
      async newContext() {
        contextCalls++
        const mode = process.env.FAKE_PW_MODE || 'pass'
        if (mode === 'crash-second' && contextCalls === 2) {
          throw new Error('browser process closed')
        }
        if (mode === 'unhandled-rejection') {
          Promise.reject(new Error('stray async rejection'))
          await new Promise((r) => setTimeout(r, 50))
        }
        const pages = []
        return {
          setDefaultTimeout() {},
          pages() { return pages },
          async newPage() { const p = makePage(mode); pages.push(p); return p },
          async close() {},
        }
      },
      async close() {},
    }
  },
}
module.exports = { chromium }
`

// fakeNodeModules is a node_modules holding fakePlaywright.
func fakeNodeModules(t *testing.T) string {
	t.Helper()
	nodeModules := filepath.Join(t.TempDir(), "node_modules")
	pwDir := filepath.Join(nodeModules, "@playwright", "test")
	if err := os.MkdirAll(pwDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pwDir, "index.js"), []byte(fakePlaywright), 0o644); err != nil {
		t.Fatal(err)
	}
	return nodeModules
}

func TestDriverScriptExecution(t *testing.T) {
	needNode(t)
	nodeModules := fakeNodeModules(t)
	driver, err := filepath.Abs("driver/run.cjs")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		only       string
		e2eMode    string
		pwMode     string
		wantCode   int
		wantNoFile bool
		wantPassed bool
		wantErr    string
	}{
		{
			name:       "normal pass",
			only:       "load",
			e2eMode:    "sqlite",
			pwMode:     "pass",
			wantCode:   0,
			wantPassed: true,
		},
		{
			name:       "flow assertion failure",
			only:       "load",
			e2eMode:    "sqlite",
			pwMode:     "fail-step",
			wantCode:   1,
			wantPassed: false,
		},
		{
			name:       "crash mid-run writes no partial json",
			only:       "load,new-conversation",
			e2eMode:    "sqlite",
			pwMode:     "crash-second",
			wantCode:   2,
			wantNoFile: true,
			wantErr:    "driver exited abnormally (code 2)",
		},
		{
			name:       "unhandled rejection exits 2 without writing json",
			only:       "load",
			e2eMode:    "sqlite",
			pwMode:     "unhandled-rejection",
			wantCode:   2,
			wantNoFile: true,
			wantErr:    "driver exited abnormally (code 2)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			out := filepath.Join(dir, "driver.json")
			cmd := exec.Command("node", driver)
			cmd.Env = append(os.Environ(),
				"NODE_PATH="+nodeModules,
				"E2E_BASE=http://127.0.0.1:1",
				"E2E_CONTROL=http://127.0.0.1:1",
				"E2E_MODE="+tc.e2eMode,
				"E2E_ONLY="+tc.only,
				"E2E_OUT="+out,
				"E2E_ARTIFACTS="+dir,
				"FAKE_PW_MODE="+tc.pwMode,
			)
			output, runErr := cmd.CombinedOutput()
			gotCode := 0
			if runErr != nil {
				var exitErr *exec.ExitError
				if !errors.As(runErr, &exitErr) {
					t.Fatalf("node error = %v\n%s", runErr, output)
				}
				gotCode = exitErr.ExitCode()
			}
			if gotCode != tc.wantCode {
				t.Fatalf("exit code = %d, want %d\n%s", gotCode, tc.wantCode, output)
			}
			if tc.wantNoFile {
				if _, statErr := os.Stat(out); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("expected no driver.json on abnormal exit, stat err = %v", statErr)
				}
			}
			run, err := checkDriverRun(out, runErr)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("checkDriverRun error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkDriverRun failed: %v\n%s", err, output)
			}
			if len(run.Flows) != 1 || run.Flows[0].Passed != tc.wantPassed {
				t.Fatalf("unexpected run = %+v", run)
			}
		})
	}
}

// runFakeDriver runs driver/run.cjs for the load flow on the fake browser
// and returns its artifacts directory. The server log holds a line from
// before the flow; the fake appends another while it runs.
func runFakeDriver(t *testing.T, pwMode string) string {
	t.Helper()
	needNode(t)
	driver, err := filepath.Abs("driver/run.cjs")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	serverLog := filepath.Join(dir, "server.log")
	if err := os.WriteFile(serverLog, []byte("before the flow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs, err := json.Marshal(map[string]string{"i1": serverLog})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", driver)
	cmd.Env = append(os.Environ(),
		"NODE_PATH="+fakeNodeModules(t),
		"E2E_BASE=http://127.0.0.1:1",
		"E2E_CONTROL=http://127.0.0.1:1",
		"E2E_MODE=sqlite",
		"E2E_ONLY=load",
		"E2E_OUT="+filepath.Join(dir, "driver.json"),
		"E2E_ARTIFACTS="+dir,
		"E2E_LOGS="+string(logs),
		"FAKE_LOG="+serverLog,
		"FAKE_PW_MODE="+pwMode,
	)
	if out, err := cmd.CombinedOutput(); err != nil && pwMode == "pass" {
		t.Fatalf("node: %v\n%s", err, out)
	}
	return dir
}

// A failed flow leaves what is needed to say which side was wrong: the
// failing step, the page's requests with the instance that answered, the
// page's state, and the server-side log lines written while it ran.
func TestFailedFlowLeavesDiag(t *testing.T) {
	dir := runFakeDriver(t, "fail-step")
	raw, err := os.ReadFile(filepath.Join(dir, "diag-load.json"))
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Flow       string `json:"flow"`
		FailedStep string `json:"failed_step"`
		Timeline   []struct {
			Ev       string `json:"ev"`
			Path     string `json:"path"`
			Status   int    `json:"status"`
			Instance string `json:"instance"`
		} `json:"timeline"`
		Pages []struct {
			URL      string `json:"url"`
			Composer string `json:"composer"`
		} `json:"pages"`
		Logs []struct{ Name, File string } `json:"logs"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("diag: %v\n%s", err, raw)
	}
	if d.Flow != "load" || d.FailedStep != "index 200" {
		t.Errorf("flow %q step %q, want load / index 200", d.Flow, d.FailedStep)
	}
	if len(d.Timeline) != 2 || d.Timeline[0].Ev != "request" || d.Timeline[1].Ev != "response" ||
		d.Timeline[1].Path != "/api/v1/models" || d.Timeline[1].Status != 500 || d.Timeline[1].Instance != "i1" {
		t.Errorf("timeline %+v, want the request and its 500 from i1", d.Timeline)
	}
	if len(d.Pages) != 1 || d.Pages[0].URL != "http://fake/" || d.Pages[0].Composer != "draft" {
		t.Errorf("pages %+v, want the one page with its url and composer", d.Pages)
	}
	if len(d.Logs) != 1 || d.Logs[0].Name != "i1" {
		t.Fatalf("logs %+v, want i1's", d.Logs)
	}
	slice, err := os.ReadFile(filepath.Join(dir, d.Logs[0].File))
	if err != nil {
		t.Fatal(err)
	}
	if string(slice) != "during the flow\n" {
		t.Errorf("log slice %q, want only the line written during the flow", slice)
	}
}

func TestPassedFlowLeavesNoDiag(t *testing.T) {
	dir := runFakeDriver(t, "pass")
	if m, _ := filepath.Glob(filepath.Join(dir, "diag-*")); len(m) != 0 {
		t.Errorf("passed flow left %v", m)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "log-*")); len(m) != 0 {
		t.Errorf("passed flow left %v", m)
	}
}
