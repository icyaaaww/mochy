package wire

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// sseUpstream answers every request with body as an event stream.
func sseUpstream(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// claudeThinkingStream is an Anthropic reply with extended thinking: the
// final message_delta's output_tokens (520) already holds the 480 thinking
// tokens output_tokens_details reports.
const claudeThinkingStream = "event: message_start\ndata: " +
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",` +
	`"content":[],"usage":{"input_tokens":1000,"cache_read_input_tokens":200,"output_tokens":1}}}` + "\n\n" +
	"event: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
	"event: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}` + "\n\n" +
	"event: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}` + "\n\n" +
	"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},` +
	`"usage":{"input_tokens":1000,"cache_read_input_tokens":200,"output_tokens":520,"output_tokens_details":{"thinking_tokens":480}}}` + "\n\n" +
	"event: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n"

// responsesThinkingStream is a Responses reply whose output_tokens (500)
// already holds the 400 reasoning tokens output_tokens_details reports,
// and whose input_tokens (300) hold the 100 cached ones.
const responsesThinkingStream = "event: response.output_text.delta\ndata: " +
	`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"ok"}` + "\n\n" +
	"event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
	`"output":[{"type":"message","id":"m","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok","annotations":[]}]}],` +
	`"usage":{"input_tokens":300,"input_tokens_details":{"cached_tokens":100},"output_tokens":500,` +
	`"output_tokens_details":{"reasoning_tokens":400},"total_tokens":800}}}` + "\n\n"

// geminiThinkingStream is a Gemini streamGenerateContent reply: an earlier
// thinking chunk reports a higher interim thoughts count (50) before the
// final STOP chunk revises thoughts down to 20 beside the candidates (5),
// summed in the total (125).
const geminiThinkingStream = "data: " + `{"candidates":[{"content":{"role":"model","parts":[{"thought":true,"text":"plan"}]}}],` +
	`"usageMetadata":{"promptTokenCount":100,"thoughtsTokenCount":50,"totalTokenCount":150}}` + "\n\n" +
	"data: " + `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],` +
	`"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":5,"thoughtsTokenCount":20,"totalTokenCount":125}}` + "\n\n"

// Reasoning is billed as output, counted once, whatever the protocol
// reports: each channel's upstream answers one round with the
// usage its protocol sends for a thinking model. The round's
// message_usage, the charge on the channel's balance and the usage
// summary's tokens and cost all use the billable output: OpenAI, DeepSeek
// and OpenRouter count reasoning inside completion_tokens, xAI beside it
// (its total holds it), Anthropic inside output_tokens, Gemini apart from
// the candidates (the client adds it).
func TestCompatReasoningIsBilledOnce(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		cases := []struct {
			model, format, url string
			// the billable usage: prompt, cached, output, reasoning
			prompt, cached, output, reasoning int64
		}{
			{"gpt-5.5", "openai", fakeoai.New(t, fakeoai.Reply{Content: []string{"ok"},
				Usage: &fakeoai.Usage{PromptTokens: 75, CompletionTokens: 1186, TotalTokens: 1261, ReasoningTokens: 1024}}).URL(),
				75, 0, 1186, 1024},
			{"grok-4.5", "openai", fakeoai.New(t, fakeoai.Reply{Content: []string{"ok"},
				Usage: &fakeoai.Usage{PromptTokens: 663, CompletionTokens: 50, TotalTokens: 837, ReasoningTokens: 124}}).URL(),
				663, 0, 174, 124},
			{"deepseek-v4-pro", "deepseek", fakeoai.New(t, fakeoai.Reply{Content: []string{"ok"},
				Usage: &fakeoai.Usage{PromptTokens: 40, CompletionTokens: 300, TotalTokens: 340, ReasoningTokens: 280}}).URL(),
				40, 0, 300, 280},
			{"kimi-k2.6", "openrouter", fakeoai.New(t, fakeoai.Reply{Content: []string{"ok"},
				Usage: &fakeoai.Usage{PromptTokens: 194, CompletionTokens: 302, TotalTokens: 496, ReasoningTokens: 301}}).URL(),
				194, 0, 302, 301},
			{"claude-opus-5-5", "anthropic", sseUpstream(t, claudeThinkingStream), 1200, 200, 520, 480},
			{"gemini-3.1-pro-preview", "google", sseUpstream(t, geminiThinkingStream), 100, 0, 25, 20},
			{"gpt-6.1-sol", "openairesponses", sseUpstream(t, responsesThinkingStream), 300, 100, 500, 400},
		}
		grant := 1.0
		d := &DeployConfig{DefaultModel: cases[0].model}
		for i, c := range cases {
			d.Channels = append(d.Channels, DeployChannel{ID: fmt.Sprintf("ch%d", i), Name: c.model, Format: c.format,
				BaseURL: c.url, Key: kernel.NewSecret("sk-up"), Grant: &grant,
				Models: []DeployBinding{{ID: c.model, Input: 2, Cached: 1, Output: 8}}})
		}
		p := newCompatProcWith(t, db, Options{Deploy: d})
		p.start()
		price := usagedomain.Price{Input: usagedomain.ToMicro(2), Cached: usagedomain.ToMicro(1), Output: usagedomain.ToMicro(8)}
		for i, c := range cases {
			fs := p.chatWith("run-"+c.model, map[string]any{"model": c.model, "mode": "chat"})
			if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
				t.Fatalf("%s: run ends %v", c.model, types(fs))
			}
			u := messageUsage(t, fs)
			want := map[string]float64{"prompt_tokens": float64(c.prompt), "completion_tokens": float64(c.output),
				"total_tokens": float64(c.prompt + c.output), "reasoning_tokens": float64(c.reasoning)}
			for k, w := range want {
				if u[k] != w {
					t.Errorf("%s: message_usage %s = %v, want %v (%v)", c.model, k, u[k], w, u)
				}
			}
			charge := price.Cost(usagedomain.TokenUsage{Known: true, Input: c.prompt, CachedInput: c.cached, Output: c.output})
			if got := officialBalance(t, p, fmt.Sprintf("managed:ch%d", i)); got != usagedomain.Credits(usagedomain.ToMicro(grant)-charge) {
				t.Errorf("%s: balance %v, want %v less %d µ", c.model, got, grant, charge)
			}
		}
		var cells []usageCellOut
		p.call(http.MethodGet, "/api/v1/usage/summary", nil, http.StatusOK, &cells)
		for _, c := range cases {
			var got *usageCellOut
			for i := range cells {
				if cells[i].Model == c.model {
					got = &cells[i]
				}
			}
			total := c.prompt + c.output
			if got == nil || got.PromptTokens != c.prompt || got.CompletionTokens != c.output || got.TotalTokens != total ||
				got.CostUSD != usagedomain.EstimateUSD(c.model, total) {
				t.Errorf("%s: summary %+v, want output %d, total %d", c.model, got, c.output, total)
			}
		}
	})
}

type usageCellOut struct {
	Model            string  `json:"model"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// messageUsage is the run's one message_usage, flattened: the top-level
// counts and the completion details' reasoning_tokens.
func messageUsage(t *testing.T, fs []frame) map[string]any {
	t.Helper()
	var out map[string]any
	for _, f := range fs {
		if f.typ() != "CUSTOM" || f.ev["name"] != "message_usage" {
			continue
		}
		if out != nil {
			t.Fatalf("more than one message_usage in %v", types(fs))
		}
		v, _ := f.ev["value"].(map[string]any)
		out, _ = v["usage"].(map[string]any)
		d, _ := out["completion_token_details"].(map[string]any)
		out["reasoning_tokens"] = d["reasoning_tokens"]
		if out["reasoning_tokens"] == nil {
			out["reasoning_tokens"] = 0.0
		}
	}
	if out == nil {
		t.Fatalf("no message_usage in %v", types(fs))
	}
	return out
}

// officialBalance is the owner's balance on the official channel id.
func officialBalance(t *testing.T, p *compatProc, id string) float64 {
	t.Helper()
	var out struct {
		Channels []struct {
			ID      string
			Balance *float64
		}
	}
	p.call(http.MethodGet, "/api/v1/providers/official", nil, http.StatusOK, &out)
	for _, c := range out.Channels {
		if c.ID == id && c.Balance != nil {
			return *c.Balance
		}
	}
	t.Fatalf("no balance for %s in %+v", id, out)
	return 0
}
