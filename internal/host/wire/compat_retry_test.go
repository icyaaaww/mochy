package wire

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// customsOf is the values of the CUSTOM frames named name, in order.
func customsOf(fs []frame, name string) []map[string]any {
	var out []map[string]any
	for _, f := range fs {
		if f.typ() == "CUSTOM" && f.ev["name"] == name {
			v, _ := f.ev["value"].(map[string]any)
			out = append(out, v)
		}
	}
	return out
}

// memory-2#45 and old TestMidStreamFailureDiscardsTheRound over the real
// services: a transient 400 "tools[0].name is invalid" is retried silently on
// the channel (refusal cap). A stream cut midway is preserved under its
// original identity, then generated again as a new message with the visible
// retry notice (attempt=2, max_retries=10).
func TestCompatRetriesOnTheChannel(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Fail(400, "tools[0].function.name is invalid"),
			fakeoai.Reply{Content: []string{"hal", "f"}, CutAfter: 2}, fakeoai.Text("whole ", "reply"))
		p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return 0 }})
		p.start()
		p.configure(up)
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-retry", "", "go"))).rest()
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("stream ended %v: %v", end.ev, types(fs))
		}
		retries := customsOf(fs, "run_retry")
		if len(retries) != 1 {
			t.Fatalf("run_retry %v, want 1 (400 retry silent, mid-stream cut visible)", retries)
		}
		r := retries[0]
		if r["reason"] != "request_failed" || r["attempt"] != float64(2) || r["max_retries"] != float64(10) ||
			r["channel"] != "fake" || r["provider_id"] == "" || r["error"] == "" {
			t.Fatalf("retry %v", r)
		}
		discards := customsOf(fs, "round_discard")
		var starts []string
		for _, f := range fs {
			if f.typ() == "TEXT_MESSAGE_START" {
				starts = append(starts, f.ev["messageId"].(string))
			}
		}
		if len(discards) != 1 || len(starts) != 2 || starts[0] == starts[1] ||
			discards[0]["message_id"] != starts[0] || discards[0]["preserved"] != true {
			t.Fatalf("round_discard %v, messages %v", discards, starts)
		}
		session, _ := fs[0].ev["sessionId"].(string)
		var replies []string
		for _, m := range p.history(session).Messages {
			if m.Role == "assistant" {
				replies = append(replies, m.Content)
				cut := len(replies) == 1
				if (m.Extra["_superseded"] == true) != cut || (m.Extra["_incomplete"] == true) != cut {
					t.Fatalf("reply %q metadata %v", m.Content, m.Extra)
				}
				if len(replies) > len(starts) || m.Extra["_message_uid"] != starts[len(replies)-1] {
					t.Fatalf("reply %q identity %v, starts %v", m.Content, m.Extra["_message_uid"], starts)
				}
			}
		}
		if !slices.Equal(replies, []string{"hal", "whole reply"}) || len(up.Requests()) != 3 {
			t.Fatalf("history %v, upstream requests %d", replies, len(up.Requests()))
		}
	})
}

// untilCustom reads frames until the first CUSTOM frame with the given name.
func untilCustom(s *oldStream, name string) []frame {
	s.t.Helper()
	var fs []frame
	for {
		f, ok := s.next()
		if !ok {
			s.t.Fatalf("stream ended before CUSTOM %s: %v", name, types(fs))
		}
		fs = append(fs, f)
		if f.typ() == "CUSTOM" && f.ev["name"] == name {
			return fs
		}
	}
}

// Old TestSwitchChannelDuringRetries over the real services: a
// switch-now while the run waits to retry its warm channel moves it to the
// next at once; the old provider_fallback says the user switched, without
// the error the retry already showed.
func TestCompatSwitchNowCutsTheWait(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		a := fakeoai.New(t, fakeoai.Text("warm"), fakeoai.Fail(503, "overloaded"))
		b := fakeoai.New(t, fakeoai.Text("from b"))
		p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return time.Hour }})
		p.start()
		p.configure(a)
		p.addChannel(b, "second")
		// Serve one turn on primary a so its prompt cache is warm and the
		// next turn's 503 retry is visible and switchable.
		warm := p.send(p.chat("run-warm", "", "hi"))
		live := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-switch", warm.session, "go")))
		seen := untilCustom(live, "run_retry")
		retry := customsOf(seen, "run_retry")
		if len(retry) != 1 || retry[0]["switchable"] != true {
			t.Fatalf("frames %v", types(seen))
		}
		session, _ := seen[0].ev["sessionId"].(string)
		var out map[string]string
		p.call(http.MethodPost, sessions+session+"/switch-channel", map[string]string{"from_provider_id": retry[0]["provider_id"].(string)},
			http.StatusOK, &out)
		fs := append(seen, live.rest()...)
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" || out["status"] != "switching" {
			t.Fatalf("stream ended %v: %v", end.ev, types(fs))
		}
		fb := customsOf(fs, "provider_fallback")
		if len(fb) != 1 || fb[0]["reason"] != "skipped" || fb[0]["error"] != nil || fb[0]["to_provider_name"] != "second" {
			t.Fatalf("provider_fallback %v", fb)
		}
		if len(a.Requests()) != 2 || len(b.Requests()) != 1 {
			t.Fatalf("requests a=%d b=%d", len(a.Requests()), len(b.Requests()))
		}
		// The run ended: a switch-now reaches no call, and is accepted as the
		// old one was, published for whatever process holds the branch's run.
		p.call(http.MethodPost, sessions+session+"/switch-channel", nil, http.StatusOK, &out)
		p.call(http.MethodPost, sessions+"b-none/switch-channel", nil, http.StatusNotFound, nil)
	})
}

// Old channel_skip (service/chat.go SwitchChannel, channelSkipHints) over
// the real services: the switch-now of a run another process holds goes
// there through the store's Hints and cuts its wait as on the holder; a
// provider the model has no channel on is refused on the process asked;
// one asked from a channel the run already left is dropped.
func TestCompatSwitchNowReachesAnotherProcess(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		a := fakeoai.New(t, fakeoai.Text("warm"), fakeoai.Fail(503, "overloaded"))
		b := fakeoai.New(t, fakeoai.Text("from b"))
		holder := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return time.Hour }})
		holder.start()
		holder.configure(a)
		holder.addChannel(b, "second")
		// Serve one turn on primary a so the branch is warm on a and the
		// next turn emits a visible run_retry.
		warm := holder.send(holder.chat("run-warm-peer", "", "hi"))
		live := holder.open(holder.request(http.MethodPost, "/api/v1/chat", holder.chat("run-peer", warm.session, "go")))
		seen := untilCustom(live, "run_retry")
		retry := customsOf(seen, "run_retry")
		if len(retry) != 1 {
			t.Fatalf("frames %v", types(seen))
		}
		session, _ := seen[0].ev["sessionId"].(string)
		peer := newCompatProc(t, db)
		peer.agent = holder.agent
		peer.start()
		path := sessions + session + "/switch-channel"
		var out map[string]string
		peer.call(http.MethodPost, path, map[string]string{"provider_id": "nope"}, http.StatusBadRequest, nil)
		peer.call(http.MethodPost, path, map[string]string{"from_provider_id": "not-its-channel"}, http.StatusOK, &out)
		peer.call(http.MethodPost, path, map[string]string{"from_provider_id": retry[0]["provider_id"].(string)},
			http.StatusOK, &out)
		// The holder waits an hour to retry: only the switch ends the run.
		rest := make(chan []frame, 1)
		go func() { rest <- live.rest() }()
		var fs []frame
		select {
		case r := <-rest:
			fs = append(seen, r...)
		case <-time.After(15 * time.Second):
			t.Fatal("the switch-now made on the peer never reached the holder")
		}
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" || out["status"] != "switching" {
			t.Fatalf("stream ended %v: %v", end.ev, types(fs))
		}
		fb := customsOf(fs, "provider_fallback")
		if len(fb) != 1 || fb[0]["reason"] != "skipped" || fb[0]["to_provider_name"] != "second" {
			t.Fatalf("provider_fallback %v", fb)
		}
		if len(a.Requests()) != 2 || len(b.Requests()) != 1 {
			t.Fatalf("requests a=%d b=%d", len(a.Requests()), len(b.Requests()))
		}
	})
}

// Old TestRunResultUsesSuccessfulFallbackChannel (code:chat#96) over the
// real services: a cold primary failing its fast retries hands the call to
// the next, and the reply names the upstream model that served it, as the
// old reply's model column did: in history and in the list's responders.
// A reply that recorded none names the catalog model.
func TestCompatReplyNamesTheServingModel(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		// An empty script answers every request 500.
		a := fakeoai.New(t)
		b := fakeoai.New(t, fakeoai.Text("fallback answer"))
		p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return 0 }})
		p.start()
		p.configure(a)
		p.addChannelServing(b, "second", "successful-model")
		r := p.send(p.chat("run-served", "", "go"))
		var h struct {
			Messages []map[string]any `json:"messages"`
		}
		p.call(http.MethodGet, sessions+r.session, nil, http.StatusOK, &h)
		if n := len(h.Messages); n != 2 || h.Messages[1]["content"] != "fallback answer" ||
			h.Messages[1]["model"] != "successful-model" {
			t.Fatalf("history %v", h.Messages)
		}
		if n, m := len(a.Requests()), len(b.Requests()); n != 3 || m != 1 {
			t.Fatalf("requests first=%d second=%d, want 3 and 1", n, m)
		}
		e, _ := p.waitEntry(r.thread, r.session, func(e oldEntry) bool { return e.LatestRun != nil && e.LatestRun.Status != "running" })
		if len(e.Responders) != 1 || e.Responders[0].Model != "successful-model" {
			t.Fatalf("responders %+v", e.Responders)
		}
	})
}

// The text of one upstream failure reads the same wherever the run shows
// it: in the fallback notice leaving the cold primary, in every retry notice
// on the last-resort channel, and in the error the run ends with after the
// last channel has failed the same way (old TestErrorTextIsTheSameEverywhere).
func TestErrorTextSameInRetryFallbackAndRunError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		reply    fakeoai.Reply
		upstream string
	}{
		{"unavailable", fakeoai.Fail(503, "overloaded"), "overloaded"},
		{"rate limited", fakeoai.RateLimited("0"), "rate limited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
				a, b := fakeoai.New(t, fakeoai.Times(30, tc.reply)...), fakeoai.New(t, fakeoai.Times(30, tc.reply)...)
				p := newCompatProcWith(t, db, Options{RetryBackoff: func(int) time.Duration { return 0 }})
				p.start()
				p.configure(a)
				p.addChannel(b, "second")
				fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-text-"+tc.name, "", "go"))).rest()
				end := fs[len(fs)-1]
				want, _ := end.ev["message"].(string)
				if end.typ() != "RUN_ERROR" || !strings.Contains(want, tc.upstream) {
					t.Fatalf("run ends %v, want an error carrying %q", end.ev, tc.upstream)
				}
				retries, fb := customsOf(fs, "run_retry"), customsOf(fs, "provider_fallback")
				if len(retries) != 10 || len(fb) != 1 {
					t.Fatalf("%d retry notices and %d fallbacks, want 10 retries on the last channel and one fallback", len(retries), len(fb))
				}
				for i, r := range retries {
					if r["error"] != want {
						t.Fatalf("retry notice %d says %q, the run ends with %q", i, r["error"], want)
					}
				}
				if fb[0]["error"] != want {
					t.Fatalf("fallback notice says %q, the run ends with %q", fb[0]["error"], want)
				}
			})
		})
	}
}
