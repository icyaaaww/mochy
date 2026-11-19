package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// readRun hands a resent run's events over as they arrive, whatever the
// frames look like on the wire: CRLF line ends, comments and keepalives,
// the [DONE] sentinel, an event split across chunks. It sends the cookies of
// the context it is given.
func TestReadRunParsesTheStreamAndSendsTheCookies(t *testing.T) {
	var cookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		fmt.Fprint(w, ": keepalive\r\n\r\n")
		fmt.Fprint(w, "id: 1\r\ndata: {\"type\":\"RUN_STARTED\",\"sessionId\":\"s1\"}\r\n\r\n")
		f.Flush()
		fmt.Fprint(w, "data: {\"type\":\"TEXT_MESSAGE_CONTENT\",")
		f.Flush()
		fmt.Fprint(w, "\"delta\":\"hi\"}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	out := runNode(t, fmt.Sprintf(`'use strict'
const net = require(process.env.DRIVER + '/net.cjs')
const context = { cookies: async () => [{ name: 'tok', value: 'a b' }, { name: 'x', value: '1' }] }
;(async () => {
  const run = await net.readRun(%q, context, '{"runId":"r"}')
  const got = []
  for (let ev = await run.next(); ev; ev = await run.next()) got.push(ev)
  await run.close()
  console.log(JSON.stringify(got))
})()
`, srv.URL))
	var got []map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	if len(got) != 2 || got[0]["type"] != "RUN_STARTED" || got[0]["sessionId"] != "s1" || got[1]["type"] != "TEXT_MESSAGE_CONTENT" || got[1]["delta"] != "hi" {
		t.Errorf("events %v", got)
	}
	if cookie != "tok=a b; x=1" {
		t.Errorf("Cookie %q", cookie)
	}
}

// A resend the server refuses is an error with the status, not an empty
// stream a flow would read as a run that never started.
func TestReadRunRefusedIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	driver := runNode(t, fmt.Sprintf(`'use strict'
const net = require(process.env.DRIVER + '/net.cjs')
net.readRun(%q, { cookies: async () => [] }, '{}').then(() => console.log('ok'), (e) => console.log(e.message))
`, srv.URL))
	if want := `resent chat: 401 {"error":"unauthorized"}`; strings.TrimSpace(string(driver)) != want {
		t.Errorf("got %q, want %q", driver, want)
	}
}

// Which flows a mode runs: the cloud space flow only on a single new-server
// instance (no object store for old, a blob root per instance in multi), the
// kill and drain flows only in multi, the rest everywhere.
func TestFlowsForMode(t *testing.T) {
	out := runNode(t, `'use strict'
const flows = require(process.env.DRIVER + '/flows.cjs')
const names = {}
for (const mode of ['sqlite', 'pg', 'multi', 'old']) names[mode] = flows.forMode(mode).map((f) => f.name)
console.log(JSON.stringify(names))
`)
	var got map[string][]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	has := func(mode, flow string) bool { return slices.Contains(got[mode], flow) }
	for mode, want := range map[string]map[string]bool{
		"sqlite": {"cloud-space": true, "chaos-kill-holder": false, "long-mixed-session": true, "devices": true},
		"pg":     {"cloud-space": true, "chaos-kill-holder": false, "long-mixed-session": true, "devices": true},
		"multi":  {"cloud-space": false, "chaos-kill-holder": true, "long-mixed-session": true, "devices": true},
		"old":    {"cloud-space": false, "chaos-kill-holder": false, "long-mixed-session": true, "devices": true},
	} {
		for flow, in := range want {
			if has(mode, flow) != in {
				t.Errorf("mode %s runs %s = %v, want %v", mode, flow, has(mode, flow), in)
			}
		}
	}
	if len(got["sqlite"]) != len(got["pg"]) || len(got["sqlite"]) != len(got["old"])+1 {
		t.Errorf("flow counts sqlite %d pg %d old %d", len(got["sqlite"]), len(got["pg"]), len(got["old"]))
	}
}
