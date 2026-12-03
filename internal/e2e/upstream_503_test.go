//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// maxRetries is the old system's retry cap of a channel (run_retry's
// max_retries): a channel is asked once and retried this many times.
const maxRetries = 10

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

// TestUpstreamKeeps503: every channel of the model answers 503 for ever.
// Each channel is called once and retried up to the cap, in the order of
// the route, then the run ends with one RUN_ERROR and no half message;
// history keeps the user's message and the failure, the list says failed, and the
// branch takes the next message. The retry wait is built out (see
// instantServer); the cap, the order and the stream are the real ones.
func TestUpstreamKeeps503(t *testing.T) {
	t.Parallel()
	bin, err := instantServer()
	if err != nil {
		t.Fatal(err)
	}
	perChannel := maxRetries + 1
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			first := fakeoai.New(t, fakeoai.Times(perChannel, fakeoai.Fail(503, "overloaded"))...)
			second := fakeoai.New(t, fakeoai.Times(perChannel, fakeoai.Fail(503, "overloaded"))...)
			s := startServerBin(t, bin, "server", eng.dsn(t), filepath.Join(t.TempDir(), "state"))
			preset, _, _ := s.configureTwo(first, second)
			adm := s.newTree(preset, "hello")
			st := s.follow(adm, "")
			es := st.toEnd(t)

			var want []string
			for i := 1; i <= maxRetries; i++ {
				want = append(want, fmt.Sprintf("retry:first:%d", i))
			}
			want = append(want, "fallback:first>second:retries_exhausted")
			for i := 1; i <= maxRetries; i++ {
				want = append(want, fmt.Sprintf("retry:second:%d", i))
			}
			want = append(want, "stopped:second:all_channels_failed")
			if got := modelNotices(t, es); strings.Join(got, " ") != strings.Join(want, " ") {
				t.Fatalf("notices\n got %v\nwant %v", got, want)
			}
			errs := 0
			for _, e := range es {
				if e.Type == "RUN_ERROR" {
					errs++
				}
				if e.Type == "RUN_FINISHED" || strings.HasPrefix(e.Type, "TEXT_MESSAGE") {
					t.Fatalf("a failed run shows %s: %s", e.Type, types(es))
				}
			}
			if end := es[len(es)-1]; errs != 1 || end.Type != "RUN_ERROR" || end.Code == "" {
				t.Fatalf("RUN_ERROR x%d, ends with %s", errs, es[len(es)-1].Raw)
			}
			if e, ok := st.next(t); ok {
				t.Fatalf("the stream goes on after RUN_ERROR with %s", e.Raw)
			}
			if a, b := chatCalls(first), chatCalls(second); a != perChannel || b != perChannel {
				t.Fatalf("calls: first %d, second %d, want %d each", a, b, perChannel)
			}
			// History keeps the user's message and the failure recorded on it;
			// no assistant message, whole or partial.
			h := s.history(adm.Branch)
			if len(h) != 2 || h[0].Kind != "node" || h[0].Body.Role != "user" || h[0].text() != "hello" || h[1].Kind != "failure" {
				t.Fatalf("history = %s, want the user's message and one failure", texts(h))
			}
			var failure struct {
				Body struct {
					Kind string `json:"kind"`
					Stop struct {
						Kind    string `json:"kind"`
						Channel string `json:"channel"`
					} `json:"stop"`
				} `json:"body"`
			}
			if err := json.Unmarshal(h[1].Raw, &failure); err != nil {
				t.Fatal(err)
			}
			if f := failure.Body; f.Kind != "unavailable" || f.Stop.Kind != "all_channels_failed" || f.Stop.Channel != "second" {
				t.Fatalf("failure %s", h[1].Raw)
			}
			if got := s.latest(t, adm.Branch); got != "failed" {
				t.Fatalf("list says the run %q, want failed", got)
			}

			first.Enqueue(fakeoai.Text("back"))
			again := s.send(adm.Branch, preset, "again")
			if got := text(s.follow(again, "").toEnd(t)); got != "back" {
				t.Fatalf("the next message got %q, want back", got)
			}
		})
	}
}
