//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// chatCalls is how many chat completions up has served.
func chatCalls(up *fakeoai.Server) int { return len(up.ChatRequests()) }

// modelNotices lists the retry, fallback and stop notices of es in order,
// each as "kind:detail".
func modelNotices(t *testing.T, es []event) []string {
	t.Helper()
	var out []string
	for _, e := range es {
		if e.Type != "CUSTOM" {
			continue
		}
		var v struct {
			Attempt  int    `json:"attempt"`
			Channel  string `json:"channel"`
			From     string `json:"from_provider_name"`
			To       string `json:"to_provider_name"`
			Reason   string `json:"reason"`
			StopKind string `json:"kind"`
		}
		if err := json.Unmarshal(e.Value, &v); err != nil {
			t.Fatalf("%s value %s: %v", e.Name, e.Value, err)
		}
		switch e.Name {
		case "run_retry":
			out = append(out, fmt.Sprintf("retry:%s:%d", v.Channel, v.Attempt))
		case "provider_fallback":
			out = append(out, fmt.Sprintf("fallback:%s>%s:%s", v.From, v.To, v.Reason))
		case "run_stopped":
			out = append(out, fmt.Sprintf("stopped:%s:%s", v.Channel, v.StopKind))
		}
	}
	return out
}

// Backbone check on the real server binary: a mid-stream connection cut
// triggers one automatic retry with round_discard withdrawal, malformed tool
// arguments become a tool error result without retrying the model call, and a
// single 2 MiB SSE chunk arrives whole. Full broken-stream retry and 503
// exhaustion matrices live in internal/host/wiretest/upstream_retry_test.go.
func TestBadUpstreamStreams(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", 2<<20)

	t.Run("connection cut after partial text retries and withdraws partial round", func(t *testing.T) {
		up := fakeoai.New(t,
			fakeoai.Reply{Content: []string{"par", "tial", "ly"}, CutAfter: 2},
			fakeoai.Text("good"))
		s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
		adm := s.newTree(s.configure(up), "hello")
		es := s.follow(adm, "").toEnd(t)
		if got := modelNotices(t, es); !slices.Equal(got, []string{"retry:e2e:1"}) {
			t.Fatalf("notices %v, want [retry:e2e:1]", got)
		}
		var starts, discards []string
		for _, e := range es {
			if e.Type == "TEXT_MESSAGE_START" {
				starts = append(starts, e.MessageID)
			}
			if m, ok := e.discard(); ok {
				discards = append(discards, m)
			}
		}
		if len(starts) != 2 || starts[0] == starts[1] || !slices.Equal(discards, []string{starts[0]}) {
			t.Fatalf("round_discard = %v, starts = %v, events = %s", discards, starts, types(es))
		}
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "good" {
			t.Fatalf("the run ended with %s, text %q: %s", end.Raw, text(es), types(es))
		}
		if n := chatCalls(up); n != 2 {
			t.Fatalf("upstream calls = %d, want 2", n)
		}
		h := s.history(adm.Branch)
		if got := texts(h); got != "hello|par|good" {
			t.Fatalf("history = %q, want hello|par|good", got)
		}
		if !h[1].Body.Superseded || !h[1].Body.Incomplete || h[2].Body.Superseded || h[2].Body.Incomplete {
			t.Fatalf("history flags: par=(superseded=%v incomplete=%v), good=(superseded=%v incomplete=%v)",
				h[1].Body.Superseded, h[1].Body.Incomplete, h[2].Body.Superseded, h[2].Body.Incomplete)
		}
	})

	t.Run("tool arguments that are not JSON", func(t *testing.T) {
		up := fakeoai.New(t,
			fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_bad", Name: "update_plan", Arguments: `{"todos": [oops`}}},
			fakeoai.Text("the tool call failed"))
		s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
		adm := s.newTree(s.configure(up, "todo"), "hello")
		es := s.follow(adm, "").toEnd(t)
		if n := strings.Count(types(es), "TOOL_CALL_RESULT"); n != 1 {
			t.Fatalf("TOOL_CALL_RESULT x%d, want exactly one: %s", n, types(es))
		}
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "the tool call failed" {
			t.Fatalf("the run ended with %s, text %q: %s", end.Raw, text(es), types(es))
		}
		if got := strings.Join(modelNotices(t, es), " "); got != "" {
			t.Fatalf("notices %q: the tool's failure is a result, not a model retry", got)
		}
		calls := up.ChatRequests()
		if len(calls) != 2 {
			t.Fatalf("upstream calls = %d, want 2: the call and the reply after its result", len(calls))
		}
		const toolErr = "tools: arguments must be a JSON object"
		if !strings.Contains(string(calls[1].Body), toolErr) {
			t.Fatalf("the second call does not carry the tool result: %s", calls[1].Body)
		}
		h := s.history(adm.Branch)
		if got := roles(h); len(h) != 4 || got != "user assistant tool assistant" {
			t.Fatalf("history roles %q (%d entries)", got, len(h))
		}
		if got, want := h[2].text(), `{"error":"`+toolErr+`"}`; got != want {
			t.Fatalf("the tool result %q, want %q", got, want)
		}
		if got := h[3].text(); got != "the tool call failed" {
			t.Fatalf("the model's last reply %q", got)
		}
		oneResultPerCall(t, s, "the tool error", "main", adm.Branch)
		if got := s.latest(t, adm.Branch); got != "succeeded" {
			t.Fatalf("list says the run %q, want succeeded", got)
		}
	})

	t.Run("one chunk of 2 MB", func(t *testing.T) {
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{big}})
		s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
		adm := s.newTree(s.configure(up), "hello")
		es := s.follow(adm, "").toEnd(t)
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != big {
			t.Fatalf("the run ended with %.200s, text of %d bytes, want %d", end.Raw, len(text(es)), len(big))
		}
		if got := strings.Join(modelNotices(t, es), " "); got != "" || chatCalls(up) != 1 {
			t.Fatalf("notices %q, %d calls: a whole reply is neither retried nor asked again", got, chatCalls(up))
		}
		if got := texts(s.history(adm.Branch)); got != "hello|"+big {
			t.Fatalf("history holds %d bytes, want the reply whole (%d)", len(got), len("hello|"+big))
		}
	})
}
