package wire

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// responsesUpstream answers streamed requests with the next scripted reply
// of stream and the others (internal calls: titles, summaries) with the
// next of plain, the last one again once those run out; it records the
// request bodies. A reply starting with "event:" is an event stream, one
// starting with "400 " is that error with the rest as its JSON body, any
// other is a JSON response.
type responsesUpstream struct {
	srv           *httptest.Server
	mu            sync.Mutex
	bodies        []map[string]any
	stream, plain []string
}

func newResponsesUpstream(t *testing.T, stream []string, plain ...string) *responsesUpstream {
	t.Helper()
	u := &responsesUpstream{stream: stream, plain: plain}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		u.mu.Lock()
		u.bodies = append(u.bodies, body)
		queue := &u.plain
		if body["stream"] == true {
			queue = &u.stream
		}
		var reply string
		if len(*queue) > 0 {
			reply = (*queue)[0]
			if len(*queue) > 1 || queue == &u.stream {
				*queue = (*queue)[1:]
			}
		}
		u.mu.Unlock()
		if r.URL.Path != "/responses" || reply == "" {
			http.Error(w, "unexpected request "+r.URL.Path, http.StatusBadRequest)
			return
		}
		switch {
		case strings.HasPrefix(reply, "event:"):
			w.Header().Set("Content-Type", "text/event-stream")
		case strings.HasPrefix(reply, "400 "):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			reply = reply[4:]
		default:
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

// streamed is the bodies of the streamed requests, in order.
func (u *responsesUpstream) streamed() []map[string]any {
	var out []map[string]any
	for _, b := range u.requests() {
		if b["stream"] == true {
			out = append(out, b)
		}
	}
	return out
}

func (u *responsesUpstream) requests() []map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]map[string]any(nil), u.bodies...)
}

func responsesSSE(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		typ := e[strings.Index(e, `"type":"`)+8:]
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", typ[:strings.Index(typ, `"`)], e)
	}
	return b.String()
}

// A run on a Responses channel goes through the agent loop: the first
// reply thinks and calls a tool, the second request sends the reasoning
// back with its encrypted state and pairs the call with its result, and
// nothing is stored or chained upstream. The client's copy of the
// conversation carries none of the replay state.
func TestCompatResponsesToolRound(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		reasoning := `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"plan"}],"encrypted_content":"ENC1"}`
		call := `{"type":"function_call","id":"fc_1","call_id":"call_todo","name":"update_plan","status":"completed",` +
			`"arguments":"{\"todos\":[{\"content\":\"write\",\"activeForm\":\"Writing\",\"status\":\"pending\"}]}"}`
		usage := `"usage":{"input_tokens":20,"output_tokens":5,"total_tokens":25}`
		first := responsesSSE(
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
			`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"plan"}`,
			`{"type":"response.output_item.done","output_index":0,"item":`+reasoning+`}`,
			`{"type":"response.output_item.done","output_index":1,"item":`+call+`}`,
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[`+reasoning+`,`+call+`],`+usage+`}}`)
		msg := `{"type":"message","id":"msg_2","status":"completed","role":"assistant","content":[{"type":"output_text","text":"done","annotations":[]}]}`
		second := responsesSSE(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"done"}`,
			`{"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[`+msg+`],`+usage+`}}`)
		up := newResponsesUpstream(t, []string{first, second})
		d := &DeployConfig{DefaultModel: "gpt-6-luna", Channels: []DeployChannel{{ID: "gpt", Name: "gpt", Format: "openairesponses",
			BaseURL: up.srv.URL, Key: kernel.NewSecret("sk-up"), Models: []DeployBinding{{ID: "gpt-6-luna"}}}}}
		p := newCompatProcWith(t, db, Options{Deploy: d})
		p.start()
		fs := p.chatWith("run-responses", map[string]any{"mode": "agent",
			"agent_config": map[string]any{"system_prompt": "", "tools": []any{"todo"}, "skills": []any{}}})
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("ends %v %v", end.ev, types(fs))
		}
		bodies := up.streamed()
		if len(bodies) != 2 {
			t.Fatalf("upstream saw %d turns, want 2", len(bodies))
		}
		next := bodies[1]
		if next["store"] != false || next["previous_response_id"] != nil {
			t.Fatalf("second request is not stateless: store %v previous %v", next["store"], next["previous_response_id"])
		}
		in, _ := next["input"].([]any)
		var reasoningBack, callBack, resultBack map[string]any
		for _, v := range in {
			it, _ := v.(map[string]any)
			switch it["type"] {
			case "reasoning":
				reasoningBack = it
			case "function_call":
				callBack = it
			case "function_call_output":
				resultBack = it
			}
		}
		if reasoningBack == nil || reasoningBack["id"] != "rs_1" || reasoningBack["encrypted_content"] != "ENC1" {
			t.Fatalf("reasoning not replayed: %v", in)
		}
		if callBack == nil || resultBack == nil || callBack["call_id"] != resultBack["call_id"] || callBack["name"] != "update_plan" {
			t.Fatalf("call and result not paired: %v / %v", callBack, resultBack)
		}
		session, _ := fs[0].ev["sessionId"].(string)
		if fs[0].typ() != "RUN_STARTED" || session == "" {
			t.Fatalf("no session id in %v", fs[0].ev)
		}
		history, err := json.Marshal(p.raw(sessions + session))
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"openai_responses_items", "protocol_endpoint", "ENC1"} {
			if strings.Contains(string(history), key) {
				t.Fatalf("the client's copy carries %q: %s", key, history)
			}
		}
	})
}

// A turn on a Responses channel that overflows the window is compacted:
// the summary request goes through the same stateless row, its text
// becomes the summary, and the turn is sent again on the compacted context.
func TestCompatResponsesCompaction(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		usage := `"usage":{"input_tokens":20,"output_tokens":5,"total_tokens":25}`
		text := func(id, s string) string {
			msg := `{"type":"message","id":"` + id + `","status":"completed","role":"assistant","content":[{"type":"output_text","text":"` + s + `","annotations":[]}]}`
			return responsesSSE(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"`+s+`"}`,
				`{"type":"response.completed","response":{"id":"r_`+id+`","status":"completed","output":[`+msg+`],`+usage+`}}`)
		}
		up := newResponsesUpstream(t, []string{text("1", "first answer"),
			`400 {"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`,
			text("sum", "Summary of turn one."), text("2", "second answer")})
		d := &DeployConfig{DefaultModel: "gpt-6-luna", Channels: []DeployChannel{{ID: "gpt", Name: "gpt", Format: "openairesponses",
			BaseURL: up.srv.URL, Key: kernel.NewSecret("sk-up"), Models: []DeployBinding{{ID: "gpt-6-luna"}}}}}
		p := newCompatProcWith(t, db, Options{Deploy: d})
		p.start()
		first := p.send(p.chat("run-1", "", "hello"))
		second := p.send(p.chat("run-2", first.session, "and again"))
		if end := second.frames[len(second.frames)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("second turn ends %v", types(second.frames))
		}
		turns := up.streamed()
		if len(turns) != 4 {
			t.Fatalf("upstream saw %d requests, want 4 (turn, overflow, summary, retry)", len(turns))
		}
		if summary := fmt.Sprint(turns[2]["input"]); turns[2]["store"] != false || !strings.Contains(summary, "CRITICAL: Respond with TEXT ONLY.") {
			t.Fatalf("summary request %v", turns[2])
		}
		// The summary replaces the path before the latest reply, which stays
		// as it was, replayed from its stored items. Pure chat carries no
		// <system-reminder> tool snapshot ahead of the handoff summary.
		in, _ := turns[3]["input"].([]any)
		handoff, _ := in[0].(map[string]any)
		retry, _ := json.Marshal(in)
		if strings.Contains(string(retry), "<system-reminder>") ||
			!strings.Contains(fmt.Sprint(handoff["content"]), "Summary of turn one.") ||
			strings.Contains(string(retry), `"content":"hello"`) {
			t.Fatalf("retry is not on the compacted context: %s", retry)
		}
	})
}
