package einochat

import (
	"context"
	"net/http"

	"github.com/cloudwego/eino-ext/components/model/openrouter"
	openaiacl "github.com/cloudwego/eino-ext/libs/acl/openai"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// openRouter is the OpenRouter row (old formatFactories "openrouter"): its
// Chat Completions dialect with one reasoning field for every model.
var openRouter = format{
	newClient: newOpenRouter,
	slot:      egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "},
	found:     openRouterFound,
}

// newOpenRouter builds an OpenRouter client; a search request carries the
// web plugin, whatever the params say.
func newOpenRouter(ctx context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error) {
	c := &openrouter.Config{
		APIKey:     egress.PlaceholderKey,
		HTTPClient: hc,
		BaseURL:    cfg.BaseURL,
		Model:      cfg.Upstream,
		Reasoning:  openRouterReasoning(cfg),
	}
	if cfg.Effort != "" {
		c.Reasoning = &openrouter.Reasoning{Effort: openrouter.Effort(cfg.Effort)}
	}
	extra := map[string]any{}
	if f, err := responseFormat(cfg); err != nil {
		return nil, err
	} else if f != nil {
		extra["response_format"] = f
	}
	for k, v := range cfg.Params {
		extra[k] = v
	}
	if cfg.Search != nil {
		extra["plugins"] = []any{map[string]any{"id": "web"}}
	}
	if len(extra) > 0 {
		c.ExtraFields = extra
	}
	return openrouter.NewChatModel(ctx, c)
}

// openRouterFound is what a reply's web search found: the pages its
// url_citation annotations cite, the cited text as the snippet.
func openRouterFound(m *schema.Message) app.SearchFound {
	var found app.SearchFound
	for _, a := range openaiacl.GetAnnotations(m) {
		if c := a.URLCitation; a.Type == "url_citation" && c != nil && c.URL != "" {
			found.Hits = append(found.Hits, domain.SearchHit{Title: c.Title, URL: c.URL, Snippet: c.Content})
		}
	}
	return found
}

// openRouterReasoning is the reasoning field for cfg (old openRouterAdapter):
// OpenRouter maps an effort a model lacks to its nearest itself, so a level
// goes onto the family's official ladder only; off is enabled false; a
// family without effort words, or none, says only enabled; unset sends
// nothing. On the user's ladder every word but off is the effort.
func openRouterReasoning(cfg app.ModelConfig) *openrouter.Reasoning {
	level := familyLevel(cfg)
	enabled := level != kernel.ThinkingOff
	switch {
	case level == "":
		return nil
	case !enabled:
		return &openrouter.Reasoning{Enabled: &enabled}
	}
	r := &openrouter.Reasoning{Summary: openrouter.SummaryOfDetailed}
	if fam, ok := chatFamilies[cfg.Family.Name]; cfg.CustomThinking || ok && fam.effort {
		r.Effort = openrouter.Effort(level)
	} else {
		r.Enabled = &enabled
	}
	return r
}
