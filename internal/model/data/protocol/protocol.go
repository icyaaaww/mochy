// Package protocol implements model/app.ChatModels: one row per wire
// format in a static table, how to build a client and where the key goes.
// The Chat Completions formats (openai, and deepseek, ollama and newapi,
// which speak it too), openrouter and google are built on eino-ext
// clients; openairesponses and anthropic on the official SDKs' services.
// Other formats return domain.ErrUnsupportedFormat.
package protocol

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// format is one registered wire format.
type format struct {
	newClient func(ctx context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error)
	slot      egress.AuthSlot
	// toolImages: tool messages carry images; without it they move to a
	// user message (hoistModel).
	toolImages bool
	// found reads what a reply's search found, for a format with a
	// built-in search (domain.FormatTraits.Search); nil for one without.
	found func(*schema.Message) app.SearchFound
}

// chatCompletions is the row of every format that speaks Chat Completions
// (old formatFactories: ollama and newapi built the openai client, and
// DeepSeek goes through it too so images are sent, code:model#44).
var chatCompletions = format{
	newClient: newOpenAI,
	slot:      egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "},
}

var formats = map[domain.Format]format{
	domain.FormatOpenAI:          chatCompletions,
	domain.FormatDeepSeek:        chatCompletions,
	domain.FormatOllama:          chatCompletions,
	domain.FormatNewAPI:          chatCompletions,
	domain.FormatOpenRouter:      openRouter,
	domain.FormatAnthropic:       anthropicMessages,
	domain.FormatGoogle:          google,
	domain.FormatOpenAIResponses: openAIResponses,
}

// Models is stateless and safe for concurrent use.
type Models struct{}

var _ app.ChatModels = Models{}

// New builds a fresh client for one attempt: the key is
// egress.PlaceholderKey, rt is the only transport (behind the rewrite to
// cfg.Endpoint when set), redirects fail without being followed, and the
// SDK does not retry. The client
// is wrapped to keep foreign Extras out of the request and record
// cfg.Origin on its output, and, for a format whose tool messages carry
// only text, to move tool result images into a user message. With
// cfg.Search the format's search goes on every request and each reply
// reports what it found (searchModel); a format without one refuses.
func (Models) New(ctx context.Context, f domain.Format, cfg app.ModelConfig, rt http.RoundTripper) (einomodel.ToolCallingChatModel, error) {
	row, err := lookup(f)
	if err != nil {
		return nil, err
	}
	if cfg.Search != nil && row.found == nil {
		return nil, fmt.Errorf("protocol: format %q has no built-in search", f)
	}
	hc := &http.Client{
		Transport:     withEndpoint(rt, cfg.Endpoint, cfg.Upstream),
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("protocol: upstream redirect refused") },
	}
	inner, err := row.newClient(ctx, cfg, hc)
	if err != nil {
		return nil, err
	}
	if cfg.Search != nil {
		inner = &searchModel{inner: inner, found: row.found}
	}
	if !row.toolImages {
		inner = &hoistModel{inner: inner}
	}
	return &originModel{inner: inner, origin: cfg.Origin, endpoint: endpointPrint(string(f), cfg.BaseURL, cfg.Endpoint)}, nil
}

// Slot is where the key goes. All registered formats take it in a header
// and need no location-specific headers. An unregistered format gets the
// zero slot; New already refuses it, so nothing is sent.
func (Models) Slot(f domain.Format, _ egress.Location) (egress.AuthSlot, http.Header) {
	return formats[f].slot, nil
}

func lookup(f domain.Format) (format, error) {
	row, ok := formats[f]
	if !ok {
		return format{}, fmt.Errorf("%w: %q is not registered in protocol", domain.ErrUnsupportedFormat, f)
	}
	return row, nil
}
