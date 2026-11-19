package einochat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/cloudwego/eino-ext/components/model/openai"
	einomodel "github.com/cloudwego/eino/components/model"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/app"
)

// newOpenAI builds a Chat Completions client. The channel's dialect params
// are the operator's, so they win over the family's thinking fields.
func newOpenAI(ctx context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error) {
	effort, fields := chatThinking(cfg)
	if cfg.Effort != "" {
		effort, fields = cfg.Effort, nil
	}
	if f, err := responseFormat(cfg); err != nil {
		return nil, err
	} else if f != nil {
		fields = mergeFields(fields, map[string]any{"response_format": f})
	}
	c := &openai.ChatModelConfig{
		APIKey:          egress.PlaceholderKey,
		HTTPClient:      hc,
		BaseURL:         cfg.BaseURL,
		Model:           cfg.Upstream,
		ReasoningEffort: openai.ReasoningEffortLevel(effort),
	}
	if len(fields)+len(cfg.Params) > 0 {
		c.ExtraFields = make(map[string]any, len(fields)+len(cfg.Params))
		for k, v := range fields {
			c.ExtraFields[k] = v
		}
		for k, v := range cfg.Params {
			c.ExtraFields[k] = v
		}
	}
	return openai.NewChatModel(ctx, c)
}

// responseFormat is the Chat Completions response_format of cfg's output
// schema, nil without one; OpenRouter takes the same field.
func responseFormat(cfg app.ModelConfig) (map[string]any, error) {
	if cfg.Output == nil {
		return nil, nil
	}
	var schema map[string]any
	if err := json.Unmarshal(cfg.Output.Schema, &schema); err != nil {
		return nil, fmt.Errorf("einochat: output schema: %w", err)
	}
	return map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": cfg.Output.Name, "strict": true, "schema": schema}}, nil
}

func mergeFields(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
