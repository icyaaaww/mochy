package wire

import (
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// latestStop waits for the old activity list to show the session's latest
// run ended, and returns that run as the old client reads it, every key kept.
func (p *compatProc) latestStop(tree, session string) map[string]any {
	p.t.Helper()
	var ended map[string]any
	testkit.Eventually(p.t, "the branch to list an ended run", testkit.Patience, func() bool {
		var a struct {
			Activities map[string]struct {
				Branches []map[string]any `json:"branches"`
			} `json:"activities"`
		}
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
		for _, b := range a.Activities[tree].Branches {
			if r, ok := b["latest_run"].(map[string]any); ok && b["session_id"] == session && r["status"] != "running" {
				ended = r
				return true
			}
		}
		return false
	})
	return ended
}

// Old TestSeriesStopKind, TestRunStoppedPrecedesRunError and the
// conversation_runs.stop the old activity feed read, over the real
// services: a run that stops on its channels says how with run_stopped
// right before its RUN_ERROR, whose message is its error; the list's
// latest run of the branch keeps the same value byte for byte, as the old
// client restores its stopped line from it after a reload; a reconnect
// replays it. Switching by hand with a channel left it is channel_failed
// on the channel that failed, else all_channels_failed. Old
// TestManualCreditsFailureWaitsForASwitch: continuing with a switch runs on
// the other channel, and that run, served, has no stop.
func TestCompatRunStopIsKept(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		manual bool
		kind   string
	}{{"all channels failed", false, "all_channels_failed"}, {"channel failed by hand", true, "channel_failed"}} {
		t.Run(tc.name, func(t *testing.T) {
			matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
				// An empty script answers every request 500.
				a := fakeoai.New(t)
				p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return 0 }})
				p.start()
				p.configure(a)
				second := fakeoai.New(t, fakeoai.Text("from the second"))
				if tc.manual {
					p.call(http.MethodPut, "/api/v1/preferences", map[string]any{"manual_channel_switch": true}, http.StatusOK, nil)
					p.addChannel(second, "second")
				}
				fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-stop-kept", "", "go"))).rest()
				n := len(fs)
				if n < 3 || fs[n-1].typ() != "RUN_ERROR" || fs[n-2].typ() != "CUSTOM" || fs[n-2].ev["name"] != "run_stopped" {
					t.Fatalf("stream ends %v", types(fs))
				}
				stop, _ := fs[n-2].ev["value"].(map[string]any)
				if stop["kind"] != tc.kind || stop["channel"] != "fake" || stop["provider_id"] == "" || stop["at"] == "" ||
					stop["error"] == "" || stop["error"] != fs[n-1].ev["message"] {
					t.Fatalf("run_stopped %v, RUN_ERROR %v", stop, fs[n-1].ev)
				}
				thread, _ := fs[0].ev["threadId"].(string)
				session, _ := fs[0].ev["sessionId"].(string)
				latest := p.latestStop(thread, session)
				if latest["status"] != "failed" || !reflect.DeepEqual(latest["stop"], any(stop)) {
					t.Fatalf("latest run %v, want stop %v", latest, stop)
				}
				// A reconnect from the start, and one past run_stopped, end with it
				// and the RUN_ERROR, as the old one rebuilt both from the stored
				// failure.
				for _, from := range []string{"0", fs[n-2].id} {
					again := p.open(p.request(http.MethodGet, sessions+session+"/events?offset="+from, nil)).rest()
					m := len(again)
					at := slices.IndexFunc(again, func(f frame) bool { return f.ev["name"] == "run_stopped" })
					if m < 2 || again[m-1].typ() != "RUN_ERROR" || at < 0 || !reflect.DeepEqual(again[at].ev["value"], any(stop)) ||
						again[m-1].ev["message"] != stop["error"] {
						t.Fatalf("reconnect from %s ends %v", from, types(again))
					}
				}
				if !tc.manual {
					return
				}
				cont := p.chat("run-switched", session, "")
				cont["messages"], cont["continue"], cont["switchChannel"] = []any{}, true, true
				p.send(cont)
				if latest := p.latestStop(thread, session); latest["status"] != "succeeded" || latest["stop"] != nil ||
					len(second.Requests()) != 1 {
					t.Fatalf("switched run %v, second channel called %d times", latest, len(second.Requests()))
				}
			})
		})
	}
}

// Old TestOtherEndHasNoStop: a run that ends for a reason other than its
// channels, stopped while it waits to retry, has no stop, in the stream or
// the list.
func TestCompatOtherEndHasNoStop(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Fail(503, "overloaded"))
		p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return time.Hour }})
		p.start()
		p.configure(up)
		live := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-other-end", "", "go")))
		seen := live.until("CUSTOM")
		thread, _ := seen[0].ev["threadId"].(string)
		session, _ := seen[0].ev["sessionId"].(string)
		p.call(http.MethodPost, sessions+session+"/cancel", nil, http.StatusOK, nil)
		fs := append(seen, live.rest()...)
		if stops := customsOf(fs, "run_stopped"); len(stops) != 0 || fs[len(fs)-1].ev["code"] != "cancelled" {
			t.Fatalf("stream %v, run_stopped %v", types(fs), stops)
		}
		if latest := p.latestStop(thread, session); latest["status"] != "cancelled" || latest["stop"] != nil {
			t.Fatalf("latest run %v", latest)
		}
	})
}
