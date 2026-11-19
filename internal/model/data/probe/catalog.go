package probe

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/model/domain"
)

// geminiPage is one page of Gemini's native list.
type geminiPage struct {
	Models []struct {
		Name                       string   `json:"name"`
		DisplayName                string   `json:"displayName"`
		InputTokenLimit            num      `json:"inputTokenLimit"`
		OutputTokenLimit           num      `json:"outputTokenLimit"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	} `json:"models"`
	NextPageToken string `json:"nextPageToken"`
}

// parseGemini reads one page: the models that generate content, without
// the "models/" prefix.
func parseGemini(body []byte) ([]domain.ChannelModel, string, error) {
	var page geminiPage
	if err := json.Unmarshal(body, &page); err != nil || page.Models == nil {
		return nil, "", errShape
	}
	out := make([]domain.ChannelModel, 0, len(page.Models))
	for _, m := range page.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		if id == "" || !slices.Contains(m.SupportedGenerationMethods, "generateContent") {
			continue
		}
		out = append(out, domain.ChannelModel{
			ID:            id,
			Name:          m.DisplayName,
			ContextWindow: positive(m.InputTokenLimit),
			MaxOutput:     positive(m.OutputTokenLimit),
		})
	}
	return out, page.NextPageToken, nil
}

// catalogEntry is one model of AiHubMix's public catalog. Its list fields
// are comma-separated text; prices are USD per million tokens.
type catalogEntry struct {
	ModelID       string `json:"model_id"`
	ModelName     string `json:"model_name"`
	Types         string `json:"types"`
	ContextLength num    `json:"context_length"`
	MaxOutput     num    `json:"max_output"`
	Pricing       struct {
		Input  num `json:"input"`
		Output num `json:"output"`
	} `json:"pricing"`
}

func (e catalogEntry) llm() bool {
	return slices.Contains(strings.Split(e.Types, ","), "llm")
}

// parseCatalog reads AiHubMix's public catalog by model id.
func parseCatalog(body []byte) (map[string]catalogEntry, error) {
	var c struct {
		Data []catalogEntry `json:"data"`
	}
	if err := json.Unmarshal(body, &c); err != nil || c.Data == nil {
		return nil, errShape
	}
	out := make(map[string]catalogEntry, len(c.Data))
	for _, e := range c.Data {
		out[e.ModelID] = e
	}
	return out, nil
}

// enrich fills the key's own models in from the catalog. A model the
// catalog lists as other than an LLM (images, embeddings, speech) is left
// out; one it does not list is kept as it is.
func enrich(models []domain.ChannelModel, catalog map[string]catalogEntry) []domain.ChannelModel {
	if catalog == nil {
		return models
	}
	out := models[:0]
	for _, m := range models {
		e, known := catalog[m.ID]
		if !known {
			out = append(out, m)
			continue
		}
		if !e.llm() {
			continue
		}
		if e.ModelName != "" {
			m.Name = e.ModelName
		}
		m.ContextWindow = max(m.ContextWindow, positive(e.ContextLength))
		m.MaxOutput = max(m.MaxOutput, positive(e.MaxOutput))
		if e.Pricing.Input.ok && e.Pricing.Output.ok && e.Pricing.Input.v >= 0 && e.Pricing.Output.v >= 0 {
			in, outP := e.Pricing.Input.v, e.Pricing.Output.v
			m.PriceIn, m.PriceOut, m.PriceCurrency = &in, &outP, "USD"
		}
		out = append(out, m)
	}
	return out
}
