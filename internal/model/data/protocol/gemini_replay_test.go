package protocol_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// geminiCall is a reply part calling name with args, signed with sig ("" none).
func geminiCall(name, args, sig string) string {
	p := `{"functionCall":{"name":"` + name + `","args":` + args + `}`
	if sig != "" {
		p += `,"thoughtSignature":"` + b64(sig) + `"`
	}
	return p + "}"
}

// geminiReply is a whole response object of parts, finished.
func geminiReply(parts ...string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[` + strings.Join(parts, ",") + `]},"finishReason":"STOP"}]}`
}

// modelTurns are the parts of each model content of request i.
func modelTurns(t *testing.T, n *native, i int) [][]map[string]any {
	t.Helper()
	var out [][]map[string]any
	for _, c := range n.requests()[i].Body["contents"].([]any) {
		c := c.(map[string]any)
		if c["role"] != "model" {
			continue
		}
		var parts []map[string]any
		for _, p := range c["parts"].([]any) {
			parts = append(parts, p.(map[string]any))
		}
		out = append(out, parts)
	}
	return out
}

func results(reply *schema.Message, texts ...string) []*schema.Message {
	var out []*schema.Message
	for i, tc := range reply.ToolCalls {
		out = append(out, &schema.Message{Role: schema.Tool, ToolCallID: tc.ID, ToolName: tc.Function.Name, Content: texts[i]})
	}
	return out
}

// A reply's part signatures go back to its parts as history gives them
// back: matched from the last part, reasoning skipped and a text history
// put first left unsigned; a reply flattened to text carries the last of
// them, unless it has calls. Only the message's own keys are read, since
// history keeps no part's or call's Extra.
func TestGeminiPartSignaturesReplayed(t *testing.T) {
	const origin = "ch-1/gemini-3.8-flash"
	cfg := geminiCfg("gemini-3.8-flash", "", false)
	cfg.Origin = origin
	img := "aGVsbG8="
	mark := func(m *schema.Message) *schema.Message { m.Extra["mochy.origin"] = origin; return m }
	for _, tt := range []struct {
		name  string
		reply *schema.Message
		want  []string // each model part's signature, "" none
	}{
		{"reasoning skipped, a text put first", mark(&schema.Message{Role: schema.Assistant,
			Extra: map[string]any{"gemini_part_signatures": [][]byte{[]byte("p1"), []byte("p2")}},
			AssistantGenMultiContent: []schema.MessageOutputPart{{Type: schema.ChatMessagePartTypeText, Text: "pre"},
				{Type: schema.ChatMessagePartTypeReasoning, Reasoning: &schema.MessageOutputReasoning{Text: "r"}},
				{Type: schema.ChatMessagePartTypeText, Text: "cap"},
				{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageOutputImage{MessagePartCommon: schema.MessagePartCommon{
					Base64Data: &img, MIMEType: "image/png"}}}}}), []string{"", "p1", "p2"}},
		{"neither a part's nor a call's own Extra is read", mark(&schema.Message{Role: schema.Assistant,
			Extra: map[string]any{"gemini_part_signatures": [][]byte{nil, []byte("p2")}},
			AssistantGenMultiContent: []schema.MessageOutputPart{
				{Type: schema.ChatMessagePartTypeText, Text: "a", Extra: map[string]any{"gemini_thought_signature": []byte("own")}},
				{Type: schema.ChatMessagePartTypeText, Text: "b"}},
			ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "a", Arguments: "{}"},
				Extra: map[string]any{"gemini_thought_signature": []byte("call")}}}}), []string{"", "p2", ""}},
		{"flattened, several signatures", mark(&schema.Message{Role: schema.Assistant, Content: "t",
			Extra: map[string]any{"gemini_part_signatures": [][]byte{[]byte("p1"), nil, []byte("p3"), nil}}}), []string{"p3"}},
		{"flattened, the message's own", mark(&schema.Message{Role: schema.Assistant, Content: "t",
			Extra: map[string]any{"gemini_thought_signature": []byte("m")}}), []string{"m"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := newNative(t, geminiJSON(geminiOK))
			if _, err := call(t, n.attempt(domain.FormatGoogle, cfg), false, []*schema.Message{schema.UserMessage("a"), tt.reply,
				schema.UserMessage("b")}); err != nil {
				t.Fatal(err)
			}
			parts := modelTurns(t, n, 0)[0]
			if len(parts) != len(tt.want) {
				t.Fatalf("parts %v", parts)
			}
			for i, p := range parts {
				want := any(nil)
				if tt.want[i] != "" {
					want = b64(tt.want[i])
				}
				if p["thoughtSignature"] != want {
					t.Fatalf("part %d %v, want signature %q", i, p, tt.want[i])
				}
			}
		})
	}
	// Flattened with calls: the text goes unsigned, the calls carry theirs.
	n := newNative(t, geminiJSON(geminiOK))
	reply := mark(&schema.Message{Role: schema.Assistant, Content: "t", Extra: map[string]any{
		"gemini_part_signatures": [][]byte{[]byte("p1")}, "gemini_call_signatures": map[string][]byte{"c1": []byte("c")}},
		ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "a", Arguments: "{}"}}}})
	if _, err := call(t, n.attempt(domain.FormatGoogle, cfg), false, append([]*schema.Message{schema.UserMessage("a"), reply},
		results(reply, "A")...)); err != nil {
		t.Fatal(err)
	}
	if parts := modelTurns(t, n, 0)[0]; parts[0]["thoughtSignature"] != nil || parts[1]["thoughtSignature"] != b64("c") {
		t.Fatalf("parts %v", parts)
	}
}

// Signatures go back only to the endpoint that made them: a reply of
// another origin, of the same origin at another address, or of none goes
// unsigned; one written before addresses were recorded is judged by its
// origin. Across A, B and A again, each call carries its own origin's.
func TestGeminiSignaturesFollowTheirOrigin(t *testing.T) {
	cfgA, cfgB := geminiCfg("gemini-3.8-flash", "", false), geminiCfg("gemini-3.8-flash", "", false)
	cfgA.Origin, cfgB.Origin = "ch-a/gemini-3.8-flash", "ch-b/gemini-3.8-flash"
	n := newNative(t, geminiSSE(geminiReply(geminiCall("Read", `{"p":"a"}`, "sa"))),
		geminiSSE(geminiReply(geminiCall("Read", `{"p":"b"}`, "sb"))), geminiJSON(geminiOK))
	r1, err := call(t, n.attempt(domain.FormatGoogle, cfgA), true, hi())
	if err != nil {
		t.Fatal(err)
	}
	back1 := storedAgain(t, r1)
	in2 := append(append(hi(), back1), results(back1, "A")...)
	r2, err := call(t, n.attempt(domain.FormatGoogle, cfgB), true, in2)
	if err != nil {
		t.Fatal(err)
	}
	back2 := storedAgain(t, r2)
	if _, err := call(t, n.attempt(domain.FormatGoogle, cfgA), false, append(append(in2, back2), results(back2, "B")...)); err != nil {
		t.Fatal(err)
	}
	if turns := modelTurns(t, n, 1); turns[0][0]["thoughtSignature"] != nil {
		t.Fatalf("B was sent A's signature: %v", turns)
	}
	turns := modelTurns(t, n, 2)
	if turns[0][0]["thoughtSignature"] != b64("sa") || turns[1][0]["thoughtSignature"] == b64("sb") {
		t.Fatalf("A again: %v", turns)
	}

	for _, tt := range []struct {
		name   string
		extra  map[string]any
		signed bool
	}{
		{"no origin", map[string]any{}, false},
		{"another address", map[string]any{"mochy.origin": cfgA.Origin, "protocol_endpoint": "elsewhere"}, false},
		{"recorded before addresses", map[string]any{"mochy.origin": cfgA.Origin}, true},
	} {
		n := newNative(t, geminiJSON(geminiOK))
		tt.extra["gemini_call_signatures"] = map[string][]byte{"c1": []byte("s")}
		reply := &schema.Message{Role: schema.Assistant, Extra: tt.extra,
			ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "Read", Arguments: "{}"}}}}
		if _, err := call(t, n.attempt(domain.FormatGoogle, cfgA), false, append(append(hi(), reply), results(reply, "A")...)); err != nil {
			t.Fatal(err)
		}
		if got := modelTurns(t, n, 0)[0][0]["thoughtSignature"] == b64("s"); got != tt.signed {
			t.Fatalf("%s: signed %t", tt.name, got)
		}
	}
}

// A call arrives with its signature on its own frame, so a stream broken
// after it still keeps the signature for the turn to go on with.
func TestGeminiSignedCallSurvivesABrokenStream(t *testing.T) {
	var second []byte
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > 1 {
			second, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, geminiOK)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"candidates":[{"content":{"role":"model","parts":[`+geminiCall("Read", `{"p":"a"}`, "sa")+`]}}]}`)
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	cfg := geminiCfg("gemini-3.8-flash", "", false)
	cfg.Origin, cfg.BaseURL = "ch-1/gemini-3.8-flash", srv.URL
	a := newRawAttempt(t, &upstream{hc: srv.Client()}, domain.FormatGoogle, cfg)
	sr, err := a.client.Stream(t.Context(), hi())
	if err != nil {
		t.Fatal(err)
	}
	var frames []*schema.Message
	for {
		f, err := sr.Recv()
		if err != nil {
			if err == io.EOF {
				t.Fatal("the broken stream ended cleanly")
			}
			break
		}
		frames = append(frames, f)
	}
	partial, err := schema.ConcatMessages(frames)
	if err != nil || len(partial.ToolCalls) != 1 {
		t.Fatalf("partial %+v err %v", partial, err)
	}
	back := storedAgain(t, partial)
	next := newRawAttempt(t, &upstream{hc: srv.Client()}, domain.FormatGoogle, cfg)
	if _, err := call(t, next, false, append(append(hi(), back), results(back, "A")...)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(second, []byte(`"thoughtSignature":"`+b64("sa")+`"`)) {
		t.Fatalf("the turn went on without the call's signature: %s", second)
	}
}

// An image reply of a caption T and an image I, flattened by history to
// its caption, goes back with the last signature on the text; given back
// as its parts, which history does not keep, each part carries its own.
func TestGeminiImageReplySignaturesBothWays(t *testing.T) {
	reply := geminiReply(`{"text":"T","thoughtSignature":"`+b64("st")+`"}`,
		`{"inlineData":{"mimeType":"image/png","data":"aGVsbG8="},"thoughtSignature":"`+b64("si")+`"}`)
	n := newNative(t, geminiJSON(reply), geminiJSON(geminiOK))
	cfg := geminiCfg("gemini-nano-banana-2.1", "", false)
	cfg.Origin = "ch-1/gemini-nano-banana-2.1"
	got, err := call(t, n.attempt(domain.FormatGoogle, cfg), false, hi())
	if err != nil {
		t.Fatal(err)
	}
	flat := storedAgain(t, &schema.Message{Role: got.Role, Content: got.Content, Extra: got.Extra})
	if _, err := call(t, n.attempt(domain.FormatGoogle, cfg), false, append(hi(), flat, schema.UserMessage("bluer"))); err != nil {
		t.Fatal(err)
	}
	parts := modelTurns(t, n, 1)[0]
	if len(parts) != 1 || parts[0]["text"] != "T" || parts[0]["thoughtSignature"] != b64("si") {
		t.Fatalf("flattened %v", parts)
	}
	if !bytes.Contains(n.requests()[1].Raw, []byte(`"thoughtSignature":"`+b64("si")+`"`)) {
		t.Fatalf("raw %s", n.requests()[1].Raw)
	}
	kept := &schema.Message{Role: got.Role, AssistantGenMultiContent: got.AssistantGenMultiContent, Extra: got.Extra}
	if _, err := call(t, n.attempt(domain.FormatGoogle, cfg), false, append(hi(), kept, schema.UserMessage("bluer"))); err != nil {
		t.Fatal(err)
	}
	parts = modelTurns(t, n, 2)[0]
	if len(parts) != 2 || parts[0]["text"] != "T" || parts[0]["thoughtSignature"] != b64("st") ||
		parts[1]["inlineData"] == nil || parts[1]["thoughtSignature"] != b64("si") {
		t.Fatalf("kept as parts %v", parts)
	}
}
