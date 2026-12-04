package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

func TestCompatChatForwardedPropsImageParamsAndModel(t *testing.T) {
	t.Run("top-level image_params and image_model map to AgentSelection", func(t *testing.T) {
		w := newWorld(t)
		w.models = append(w.models, modelapp.ModelEntry{ID: "mdl-img", Key: "img-model-key", Name: "Image Model"})
		body := map[string]any{
			"runId":    "run-img-1",
			"messages": []any{userMessage("draw a mountain")},
			"forwardedProps": map[string]any{
				"mode":        "agent",
				"model":       "difftest-model",
				"image_model": "img-model-key",
				"image_params": map[string]any{
					"aspect_ratio": "16:9",
					"resolution":   "2K",
					"n":            2,
				},
				"agent_config": map[string]any{
					"system_prompt": "artist",
					"tools":         []any{"image"},
					"skills":        []any{},
				},
			},
		}
		w.admitOut = runapp.AdmitOutput{Tree: "t1", Branch: "b1", Run: "r1", Exec: "x1"}
		w.addConfigRun("r1", "b1", "run-img-1", agentdomain.RunConfig{
			Model: "mdl1", Mode: agentdomain.ModeAgent,
			ImageParams: &agentdomain.ImageParams{AspectRatio: "16:9", Resolution: "2K", N: 2},
		}, nil, time.Now())
		w.stream("x1", rundomain.Completed())

		rec := w.do(http.MethodPost, "/v1/chat", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
		}
		if len(w.admitted) != 1 {
			t.Fatalf("admitted = %d, want 1", len(w.admitted))
		}
		in, ok := w.admitted[0].(runapp.AdmitRunInput)
		if !ok || in.Agent == nil {
			t.Fatalf("admitted[0] = %#v", w.admitted[0])
		}
		if in.Agent.ImageModel == nil || *in.Agent.ImageModel != "mdl-img" || in.Agent.ImageParams == nil ||
			in.Agent.ImageParams.AspectRatio != "16:9" || in.Agent.ImageParams.Resolution != "2K" || in.Agent.ImageParams.N != 2 {
			t.Fatalf("AgentSelection = %+v", in.Agent)
		}

		// RUN_STARTED emits camelCase imageParams.
		evs := events(t, rec)
		if len(evs) == 0 || evs[0].m["type"] != "RUN_STARTED" {
			t.Fatalf("events = %+v", evs)
		}
		rawIP, err := json.Marshal(evs[0].m["imageParams"])
		if err != nil {
			t.Fatal(err)
		}
		if string(rawIP) != `{"aspectRatio":"16:9","n":2,"resolution":"2K"}` {
			t.Fatalf("RUN_STARTED.imageParams = %s", rawIP)
		}
	})

	t.Run("strict agent_config still rejects image_params or image_model inside agent_config", func(t *testing.T) {
		w := newWorld(t)
		body := map[string]any{
			"runId":    "run-bad-cfg",
			"messages": []any{userMessage("hi")},
			"forwardedProps": map[string]any{
				"mode": "agent",
				"agent_config": map[string]any{
					"system_prompt": "artist",
					"image_model":   "img-model-key",
				},
			},
		}
		rec := w.do(http.MethodPost, "/v1/chat", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 for unknown agent_config field", rec.Code)
		}
	})

	t.Run("invalid top-level image_params returns 400 invalid_image_params", func(t *testing.T) {
		for name, bad := range map[string]any{
			"non-object":    "16:9",
			"unknown field": map[string]any{"bogus": true},
		} {
			t.Run(name, func(t *testing.T) {
				w := newWorld(t)
				body := send("hi")
				body["forwardedProps"].(map[string]any)["image_params"] = bad
				rec := w.do(http.MethodPost, "/v1/chat", body)
				b := jsonBody(t, rec)
				if rec.Code != http.StatusBadRequest || b["code"] != "invalid_image_params" {
					t.Fatalf("%d %v, want 400 invalid_image_params", rec.Code, b)
				}
			})
		}
	})

	t.Run("admission image guard errors map to 400 codes", func(t *testing.T) {
		cases := []struct {
			err      error
			wantCode string
			wantSub  string
		}{
			{fmt.Errorf("%w: model t2i does not support agent mode", rundomain.ErrModelAgentUnsupported), "model_agent_unsupported", "does not support agent mode"},
			{fmt.Errorf("%w: %w: bad ratio", rundomain.ErrInvalidImageParams, modeldomain.ErrInvalidImageParams), "invalid_image_params", "bad ratio"},
			{fmt.Errorf("%w: model t2i does not support image input", rundomain.ErrModelImageUnsupported), "model_image_unsupported", "does not support image input"},
			{fmt.Errorf("%w: max 3", rundomain.ErrImageTooMany), "binary_part_too_many", "max 3"},
		}
		for _, tc := range cases {
			w := newWorld(t)
			w.admitErr = tc.err
			rec := w.do(http.MethodPost, "/v1/chat", send("hi"))
			b := jsonBody(t, rec)
			if rec.Code != http.StatusBadRequest || b["code"] != tc.wantCode || !strings.Contains(fmt.Sprint(b["error"]), tc.wantSub) {
				t.Fatalf("err=%v -> %d %v, want 400 %q containing %q", tc.err, rec.Code, b, tc.wantCode, tc.wantSub)
			}
		}
	})
}
