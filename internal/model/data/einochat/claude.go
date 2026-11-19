package einochat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/claude"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
)

// anthropic is the Messages API row (old formatFactories "anthropic"). A
// tool_result carries images itself.
var anthropic = format{
	newClient:  newClaude,
	slot:       egress.AuthSlot{Header: "X-Api-Key"},
	toolImages: true,
}

// The Extra keys the claude client keeps a reply's thinking under
// (eino-ext claude keyOfThinking, keyOfThinkingSignature). History stores
// the signature (claudeSignature, registered); the thinking is the
// message's ReasoningContent, put back under its key before a request.
const (
	claudeThinking  = "_eino_claude_thinking"
	claudeSignature = "_eino_claude_thinking_signature"
)

// newClaude builds a Messages API client (old newClaude). Thinking, effort
// and the channel's params are request fields of the client, so Generate,
// Stream and a client bound to tools all send them; the params, the
// operator's, win. Every request marks cache breakpoints on the system
// prompt and the last message, so each reuses the previous one's prefix.
// The SDK does not retry (MaxRetries 0): the call does.
func newClaude(ctx context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error) {
	maxTokens := cfg.MaxOutput
	if maxTokens == 0 {
		maxTokens = claudeMaxOutputTokens(cfg.Upstream)
	}
	fields := claudeThinkingFields(cfg)
	if cfg.Effort != "" {
		fields = map[string]any{"thinking": map[string]any{"type": "adaptive", "display": "summarized"}, "output_config.effort": cfg.Effort}
	}
	if cfg.Output != nil {
		var schema map[string]any
		if err := json.Unmarshal(cfg.Output.Schema, &schema); err != nil {
			return nil, fmt.Errorf("einochat: output schema: %w", err)
		}
		fields["output_config.format"] = map[string]any{"type": "json_schema", "schema": schema}
	}
	for k, v := range cfg.Params {
		fields[k] = v
	}
	c := &claude.Config{APIKey: egress.PlaceholderKey, HTTPClient: hc, Model: cfg.Upstream, MaxTokens: maxTokens,
		MaxRetries: new(int), AutoCacheControl: &claude.CacheControl{}, AdditionalRequestFields: fields}
	if cfg.BaseURL != "" {
		c.BaseURL = &cfg.BaseURL
	}
	raw, err := claude.NewChatModel(ctx, c)
	if err != nil {
		return nil, err
	}
	return &claudeModel{raw: raw}, nil
}

// claudeThinkingFields is what a Messages API request carries for cfg
// (old claudeAdapter.injectOpts and effort; code:model#50): off is
// thinking disabled; anything else is adaptive thinking, shown summarized
// (Claude 5 sends only the signature otherwise), its effort in
// output_config where the level is a word the family takes. Nothing asks
// for a thinking budget, which Haiku 5.5 rejects. Unset, auto and a level
// with nothing near on the family's ladder go adaptive with no effort: the
// model decides, and sending no thinking at all lets some gateways stream
// it as plain text.
func claudeThinkingFields(cfg app.ModelConfig) map[string]any {
	level := familyLevel(cfg)
	if level == kernel.ThinkingOff {
		return map[string]any{"thinking": map[string]any{"type": "disabled"}}
	}
	fields := map[string]any{"thinking": map[string]any{"type": "adaptive", "display": "summarized"}}
	if level != "" && (cfg.CustomThinking || familyEffort(cfg.Family.Name)) {
		fields["output_config.effort"] = string(level)
	}
	return fields
}

// claudeModel sends history's thinking back and makes Generate a collected
// Stream: the SDK refuses a non-streamed request whose output budget may
// take over ten minutes, which every current model's is (old adapter's
// stream fallback), and the stream reports the same reply and usage.
type claudeModel struct {
	raw einomodel.ToolCallingChatModel
}

func (m *claudeModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	sr, err := m.Stream(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return collectStream(sr)
}

func collectStream(sr *schema.StreamReader[*schema.Message]) (*schema.Message, error) {
	defer sr.Close()
	var (
		chunks   []*schema.Message
		usage    schema.TokenUsage
		reported bool
	)
	for {
		c, err := sr.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if c != nil && c.ResponseMeta != nil && c.ResponseMeta.Usage != nil {
			app.MergeUsage(&usage, c.ResponseMeta.Usage)
			reported = true
		}
		chunks = append(chunks, c)
	}
	out, err := schema.ConcatMessages(chunks)
	if err != nil {
		return nil, err
	}
	if reported && out != nil {
		if out.ResponseMeta == nil {
			out.ResponseMeta = &schema.ResponseMeta{}
		}
		u := usage
		out.ResponseMeta.Usage = &u
	}
	return out, nil
}

func (m *claudeModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (
	*schema.StreamReader[*schema.Message], error) {
	sr, err := m.raw.Stream(ctx, withClaudeThinking(input), opts...)
	if err != nil {
		return nil, claudeFit(err)
	}
	return schema.StreamReaderWithConvert(sr, func(c *schema.Message) (*schema.Message, error) {
		if c != nil {
			delete(c.Extra, claudeThinking)
		}
		return c, nil
	}), nil
}

func (m *claudeModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	raw, err := m.raw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &claudeModel{raw: raw}, nil
}

// withClaudeThinking gives each signed reply its thinking under the key
// the client sends it from, copying the messages it changes. The thinking
// is the reply's own: replies are kept whole, and a signature is only
// valid with the thinking it signed.
func withClaudeThinking(input []*schema.Message) []*schema.Message {
	var out []*schema.Message
	for i, m := range input {
		if m == nil || m.Role != schema.Assistant || m.ReasoningContent == "" || m.Extra[claudeSignature] == nil {
			continue
		}
		if _, ok := m.Extra[claudeThinking]; ok {
			continue
		}
		if out == nil {
			out = append([]*schema.Message(nil), input...)
		}
		c := *m
		c.Extra = make(map[string]any, len(m.Extra)+1)
		for k, v := range m.Extra {
			c.Extra[k] = v
		}
		c.Extra[claudeThinking] = m.ReasoningContent
		out[i] = &c
	}
	if out == nil {
		return input
	}
	return out
}

// claudeOutputLimit is the Messages API rejection of input plus max_tokens
// over the window: input, then window.
var claudeOutputLimit = regexp.MustCompile("input length and `max_tokens` exceed context limit: (\\d+) \\+ \\d+ > (\\d+)")

// claudeMinOutput is the smallest output budget worth a request; below it
// the input itself has filled the window.
const claudeMinOutput = 3000

// claudeFit is err, or the OutputTooLong naming what the window leaves
// (old fitOutput: window - input - 1000); with less than claudeMinOutput
// left err stays the rejection, a context overflow.
func claudeFit(err error) error {
	m := claudeOutputLimit.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	input, _ := strconv.Atoi(m[1])
	window, _ := strconv.Atoi(m[2])
	if fit := window - input - 1000; fit >= claudeMinOutput {
		return &app.OutputTooLong{MaxOutput: fit, Err: err}
	}
	return err
}

// claudeVersion reads a Claude model name's tier and version.
var claudeVersion = regexp.MustCompile(`(opus|sonnet|haiku)[-.@]?(\d+)(?:[-.](\d{1,2})(?:\D|$))?`)

// claudeMaxOutputTokens is the model's output ceiling (old
// claudeMaxOutputTokens): the Messages API requires max_tokens; asking for
// the ceiling keeps long answers possible, and a window rejection names
// what fits.
func claudeMaxOutputTokens(modelName string) int {
	name := strings.ToLower(modelName)
	if strings.Contains(name, "claude-3") {
		switch {
		case strings.Contains(name, "3-7") || strings.Contains(name, "3.7"):
			return 64_000
		case strings.Contains(name, "3-5") || strings.Contains(name, "3.5"):
			return 8192
		}
		return 4096
	}
	m := claudeVersion.FindStringSubmatch(name)
	if m == nil {
		return 128_000
	}
	major, _ := strconv.Atoi(m[2])
	minor, _ := strconv.Atoi(m[3])
	switch {
	case major != 4:
	case m[1] == "opus" && minor < 5:
		return 32_000
	case m[1] == "haiku" || minor < 6:
		return 64_000
	}
	return 128_000
}
