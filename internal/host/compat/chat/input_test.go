package chat

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
)

// Ports TestParseForwardedProps_NilProps/_ModelOnly.
func TestParseForwardedProps(t *testing.T) {
	var rq request
	if err := rq.props(nil); err != nil || rq.model != "" || rq.agent != "" || rq.mode != "" || rq.thinking != nil {
		t.Fatalf("nil props: %+v, %v", rq, err)
	}
	if err := rq.props(map[string]any{"model": "claude-opus-4-6"}); err != nil || rq.model != "claude-opus-4-6" {
		t.Fatalf("model only: %+v, %v", rq, err)
	}
	for _, bad := range []map[string]any{{"mode": "plan"}, {"mode": 1}, {"thinking": "High"}, {"thinking": 1}} {
		if err := (&request{}).props(bad); err == nil {
			t.Fatalf("props %v accepted", bad)
		}
	}
	on := map[string]any{"thinking": true, "agent": "p1", "mode": "agent", "system_prompt": "x", "agent_config": map[string]any{}}
	if err := rq.props(on); err != nil || rq.thinking == nil || *rq.thinking != kernel.ThinkingHigh || rq.agent != "p1" || rq.mode != "agent" {
		t.Fatalf("full props: %+v, %v", rq, err)
	}
}

// Ports TestBuildChatRequestFromRunInput_Continue (03-business-tests-chat
// row 49) plus the numeric-id requests the server cannot address yet.
func TestParseRequestModes(t *testing.T) {
	msgs := []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "x"}}}}
	cases := map[string]struct {
		in   map[string]any
		code string // "-" accepts
	}{
		"empty messages":            {map[string]any{"continue": true, "sessionId": "s1", "messages": []any{}}, "-"},
		"thread only":               {map[string]any{"continue": true, "threadId": "t1"}, "-"},
		"messages ignored":          {map[string]any{"continue": true, "sessionId": "s1", "messages": []any{map[string]any{"content": "x"}}}, "-"},
		"no conversation":           {map[string]any{"continue": true}, ""},
		"with regenerate":           {map[string]any{"continue": true, "sessionId": "s1", "regenerate": true}, ""},
		"with branch parent":        {map[string]any{"continue": true, "sessionId": "s1", "branchParentMessageId": 3}, ""},
		"with branch from root":     {map[string]any{"continue": true, "sessionId": "s1", "branchFromRoot": true}, ""},
		"plain send needs messages": {map[string]any{"sessionId": "s1"}, ""},
		"switching channel":         {map[string]any{"continue": true, "switchChannel": true, "sessionId": "s1"}, "-"},
		"switch without continue":   {map[string]any{"switchChannel": true, "sessionId": "s1", "messages": msgs}, ""},
		"to a channel":              {map[string]any{"continue": true, "switchChannel": true, "channel": "p2", "sessionId": "s1"}, "-"},
		"channel without switch":    {map[string]any{"continue": true, "channel": "p2", "sessionId": "s1"}, ""},
		"bad json":                  {nil, kit.CodeInvalidBody},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			raw := []byte("{")
			if c.in != nil {
				raw, _ = json.Marshal(c.in)
			}
			rq, err := parseRequest(raw, owner)
			if c.code == "-" {
				if err != nil || !rq.cont || rq.message != nil {
					t.Fatalf("parseRequest = %+v, %v; want a continue", rq, err)
				}
				return
			}
			if ie, ok := kit.AsInput(err); !ok || ie.Code != c.code {
				t.Fatalf("parseRequest err = %v, want a 400 with code %q", err, c.code)
			}
		})
	}
}

func TestParseRequestKeyAndClientID(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"runId": "run-7", "messages": []any{userMessage("hi")}})
	rq, err := parseRequest(raw, owner)
	if err != nil || rq.key != "run-7" || rq.runID != "run-7" || rq.clientID != "c1" || rq.message.Content != "hi" {
		t.Fatalf("parseRequest = %+v, %v", rq, err)
	}
	raw, _ = json.Marshal(map[string]any{"messages": []any{userMessage("hi")}})
	if rq, err = parseRequest(raw, owner); err != nil || rq.key == "" || rq.runID == "" {
		t.Fatalf("no runId: %+v, %v; want a minted one", rq, err)
	}
}

// Ports TestChatHandler_InvalidContentReturnsCode: a bare string is a 400
// invalid_content_format before any stream.
func TestChatInvalidContentIs400(t *testing.T) {
	w := newWorld(t)
	rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	if b := jsonBody(t, rec); rec.Code != http.StatusBadRequest || b["code"] != kit.CodeInvalidContent {
		t.Fatalf("%d %v, want 400 %s", rec.Code, b, kit.CodeInvalidContent)
	}
	if len(w.admitted) != 0 {
		t.Fatal("an invalid body reached admission")
	}
}

// Ports TestRuntimeAgentRequestSnapshot, TestRuntimeAgentRejectsMalformedConfig
// and TestRuntimeAgentAcceptsExplicitEmptyTools (agent row 35): agent_config
// is a strict object of known fields with string lists, an explicit empty
// list stays empty, and without the key there is no config.
func TestParseAgentConfig(t *testing.T) {
	var rq request
	full := map[string]any{"model": "test-model", "agent_config": map[string]any{"system_prompt": "concise",
		"tools": []any{"web"}, "skills": []any{}}}
	if err := rq.props(full); err != nil || rq.agent != "" || rq.config == nil || rq.config.SystemPrompt != "concise" ||
		len(rq.config.Tools) != 1 {
		t.Fatalf("snapshot: %+v %v", rq.config, err)
	}
	var plain request
	if err := plain.props(map[string]any{"model": "test-model"}); err != nil || plain.config != nil {
		t.Fatalf("plain chat acquired a config: %+v %v", plain.config, err)
	}
	for _, raw := range []any{nil, "agent", true, []any{}, map[string]any{"tools": []any{1}},
		map[string]any{"tools": "web"}, map[string]any{"untrusted_field": true}} {
		if err := (&request{}).props(map[string]any{"agent_config": raw}); err == nil {
			t.Errorf("accepted malformed agent_config %#v", raw)
		} else if _, ok := kit.AsInput(err); !ok {
			t.Errorf("agent_config %#v: %v is not a 400", raw, err)
		}
	}
	var empty request
	err := empty.props(map[string]any{"agent_config": map[string]any{"tools": []any{}, "skills": []any{}, "system_prompt": ""}})
	if err != nil || empty.config == nil || empty.config.Tools == nil || len(empty.config.Tools) != 0 {
		t.Fatalf("empty tools must remain empty: %+v %v", empty.config, err)
	}
	var prompt request
	if err := prompt.props(map[string]any{"system_prompt": "S"}); err != nil || prompt.systemPrompt != "S" {
		t.Fatalf("system_prompt: %+v %v", prompt, err)
	}
	for _, raw := range []any{123, true, []any{"img"}, map[string]any{"id": "img"}} {
		if err := (&request{}).props(map[string]any{"image_model": raw}); err == nil {
			t.Errorf("accepted non-string image_model %#v", raw)
		} else if _, ok := kit.AsInput(err); !ok {
			t.Errorf("image_model %#v: %v is not a 400", raw, err)
		}
	}
}
