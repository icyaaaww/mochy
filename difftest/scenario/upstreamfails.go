package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// failModel is the catalog model of UpstreamFails; its providers are made
// through the API so a run has channels to retry on and move between.
const failModel = "m-fail"

// modelChat is a chat-mode body for a new conversation on model.
func modelChat(run, text, model string) map[string]any {
	body := plainChat(run, text)
	body["forwardedProps"].(map[string]any)["model"] = model
	return body
}

// UpstreamFails is S20: what a run does when its upstream fails. On one
// channel, two 503s are retried on the channel and announced (run_retry
// with attempt, max_retries, channel and error), a 500 and a 429 with
// Retry-After are retried alike on their backoff (7s, off the attempt-2
// curve, so a system that honours the header shows), and a stream cut after
// its first chunk withdraws the round (round_discard) before the retry
// answers. With a second channel, a switch asked while a call is held
// moves the run on at once (provider_fallback "skipped"), a switch to a
// provider that serves nothing is refused, and the usage summary counts
// every request, rejected ones with their own outcome.
func UpstreamFails() Scenario {
	bind := func(name, provider string) HTTP {
		return HTTP{Name: name, Proc: "A", Method: http.MethodPost, Path: "/v1/providers/" + provider + "/bindings",
			Body: map[string]any{"model_id": failModel, "override_api_id": "up-" + provider}}
	}
	provider := func(name, id, key string) HTTP {
		return HTTP{Name: name, Proc: "A", Method: http.MethodPost, Path: "/v1/providers",
			Body: map[string]any{"id": id, "name": "Provider " + id, "base_url": "{{upstream}}",
				"supported_formats": []any{"openai"}, "api_key": key}}
	}
	chatOn := func(stream, run, text, lane string) []Step {
		return []Step{
			OpenSSE{Stream: stream, Proc: "A", Path: "/v1/chat", Body: modelChat(run, text+" "+fakeup.Marker(lane), failModel)},
			WaitStreamEnd{Stream: stream, Timeout: 60 * sec},
		}
	}
	switchPath := "/v1/sessions/{{skipSession}}/switch-channel"
	steps := []Step{
		StartServer{Proc: "A"},
		HTTP{Name: "create model", Proc: "A", Method: http.MethodPost, Path: "/v1/models",
			Body: map[string]any{"id": failModel, "name": "Failing Model", "context_window": 32000}},
		provider("create p-a", "p-a", "k-a"),
		bind("bind p-a", "p-a"),
		get("route with one channel", "A", "/v1/models/"+failModel+"/route"),
	}
	steps = append(steps, chatOn("503s", "run-s20-503", "two 503s", "retry")...)
	steps = append(steps, chatOn("500 and 429", "run-s20-429", "a 500 then a 429", "limited")...)
	steps = append(steps, chatOn("cut", "run-s20-cut", "a cut stream", "cut")...)
	steps = append(steps,
		provider("create p-b", "p-b", "k-b"),
		bind("bind p-b", "p-b"),
		get("route with two channels", "A", "/v1/models/"+failModel+"/route"),
		OpenSSE{Stream: "skip", Proc: "A", Path: "/v1/chat", Body: modelChat("run-s20-skip", "held "+fakeup.Marker("skip"), failModel)},
		WaitFor{Stream: "skip", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"skipSession": "sessionId"}},
		// The first call is open and its 503 not sent: the switch lands on
		// a call in flight, whatever the backoff would have been.
		WaitGate{Gate: "g20", Timeout: 20 * sec},
		HTTP{Name: "switch to a provider with no channel", Proc: "A", Method: http.MethodPost, Path: switchPath,
			Body: map[string]any{"provider_id": "p-none"}},
		HTTP{Name: "switch to the next channel", Proc: "A", Method: http.MethodPost, Path: switchPath},
		WaitStreamEnd{Stream: "skip", Timeout: 60 * sec},
		HTTP{Name: "switch after the run", Proc: "A", Method: http.MethodPost, Path: switchPath},
		get("usage summary", "A", "/v1/usage/summary"),
	)
	return Scenario{
		Name:   "s20-upstream-fails",
		Assets: []string{"memory-2#45", "code:model#14", "code:chat#50"},
		Upstream: map[string][]fakeup.Reply{
			"retry": {{Status: 503}, {Status: 503}, text("recovered after two 503s")},
			"limited": {{Status: 500}, {Status: 429, RetryAfter: "7"},
				text("recovered after a 500 and a 429")},
			"cut":  {{Text: "half of an answer", Chunks: 2, CutAfter: 1}, text("whole answer")},
			"skip": {{Status: 503, Gate: "g20"}, text("served by the next channel")},
		},
		Steps: steps,
	}
}
