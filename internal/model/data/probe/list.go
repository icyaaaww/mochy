package probe

import (
	"context"
	"net/url"
	"sort"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// geminiPages bounds how far Gemini's list is followed.
const geminiPages = 10

// openAIFormats are the formats whose channels list models OpenAI's way.
var openAIFormats = []domain.Format{domain.FormatOpenAI, domain.FormatOpenAIResponses, domain.FormatOpenRouter,
	domain.FormatNewAPI, domain.FormatOllama, domain.FormatDeepSeek}

// models reads c's list the kind's way, sorted by id. A list the kind
// cannot parse is read OpenAI's way before it is given up.
func (r *Reader) models(ctx context.Context, c app.ProbeChannel, kind string) ([]domain.ChannelModel, result) {
	var (
		models []domain.ChannelModel
		res    result
		keyed  = listJudgesKey(c, kind)
	)
	switch kind {
	case domain.ListAnthropic:
		base := baseFor(c.Channel, domain.FormatAnthropic)
		res = r.get(ctx, c, request{url: join(base, "/v1/models?limit=1000"), bound: base, header: map[string]string{"anthropic-version": "2023-06-01"},
			auth: headerKey("x-api-key", c.Key), keyed: keyed})
		models = parsed(res, parseAnthropic)
	case domain.ListGemini:
		models, res = r.gemini(ctx, c, keyed)
	case domain.ListOpenRouter:
		// The list is public; the key is checked by its balance.
		base := baseFor(c.Channel, openAIFormats...)
		res = r.get(ctx, c, request{url: join(base, "/models"), bound: base})
		models = parsed(res, parseOpenRouter)
	case domain.ListAiHubMix:
		var catalog map[string]catalogEntry
		done := make(chan struct{})
		go func() { defer close(done); catalog = r.aihubmixCatalog(ctx, c) }()
		base := baseFor(c.Channel, openAIFormats...)
		res = r.get(ctx, c, request{url: join(base, "/models"), auth: bearer(c.Key), bound: base, keyed: keyed})
		<-done
		if models = parsed(res, parseOpenAI); models != nil {
			models = enrich(models, catalog)
		}
	default:
		base := baseFor(c.Channel, openAIFormats...)
		res = r.get(ctx, c, request{url: join(base, "/models"), auth: bearer(c.Key), bound: base, keyed: keyed})
		models = parsed(res, parseOpenAI)
	}
	if res.OK && models == nil {
		res.Err = &domain.ProbeError{Kind: domain.ProbeHTTP, Status: 200}
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, res
}

// parsed is res's list read by parse, else OpenAI's way; nil when neither
// reads it.
func parsed(res result, parse func([]byte) ([]domain.ChannelModel, error)) []domain.ChannelModel {
	if !res.OK {
		return nil
	}
	if m, err := parse(res.body); err == nil {
		return m
	}
	if m, err := parseOpenAI(res.body); err == nil {
		return m
	}
	return nil
}

// gemini follows Gemini's native list page by page.
func (r *Reader) gemini(ctx context.Context, c app.ProbeChannel, keyed bool) ([]domain.ChannelModel, result) {
	base := baseFor(c.Channel, domain.FormatGoogle)
	var all []domain.ChannelModel
	token := ""
	for range geminiPages {
		q := url.Values{"pageSize": {"1000"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		res := r.get(ctx, c, request{url: join(base, "/v1beta/models?"+q.Encode()), bound: base, auth: headerKey("x-goog-api-key", c.Key), keyed: keyed})
		if !res.OK {
			return nil, res
		}
		page, next, err := parseGemini(res.body)
		if err != nil {
			return parsed(res, parseOpenAI), res
		}
		all = append(all, page...)
		if token = next; token == "" {
			return all, res
		}
	}
	return all, result{ProbeOutcome: domain.ProbeOutcome{Keyed: keyed && c.Key.Reveal() != "", OK: true}}
}

// aihubmixCatalog is AiHubMix's public catalog, nil when it cannot be
// read. It is read from the known channel's own site, from the server
// (the same for every user, no key, none of the channel's headers), and
// kept for catalogTTL.
func (r *Reader) aihubmixCatalog(ctx context.Context, c app.ProbeChannel) map[string]catalogEntry {
	r.mu.Lock()
	if r.catalog != nil && r.clock.Now().Sub(r.catalogAt) < catalogTTL {
		defer r.mu.Unlock()
		return r.catalog
	}
	r.mu.Unlock()
	res := r.get(ctx, c, request{url: join(origin(c.Preset.BaseURL), "/api/v1/models"), bound: origin(c.Preset.BaseURL), public: true})
	if !res.OK {
		return nil
	}
	catalog, err := parseCatalog(res.body)
	if err != nil {
		return nil
	}
	r.mu.Lock()
	r.catalog, r.catalogAt = catalog, r.clock.Now()
	r.mu.Unlock()
	return catalog
}
