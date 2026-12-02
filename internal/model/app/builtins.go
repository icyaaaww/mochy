package app

import (
	"slices"

	"github.com/mochyai/mochy/internal/model/domain"
)

// Deployment is what a deployment's configuration gives the model
// stack: every owner's defaults, the deployment's own channels, and the
// client keys of the catalog models only those channels serve, which the
// old system listed apart from the user's catalog.
type Deployment struct {
	Defaults       DeploymentDefaults
	Channels       []SystemChannel
	OfficialModels []string
}

// NewDeployment applies the old fallbacks to the configured catalog and
// providers (DefaultCatalog, DefaultProviders). A model a channel serves
// that the catalog lacks is added under its id, so every channel model
// resolves, and is one of the official models.
func NewDeployment(defaultModel string, catalog []DefaultModel, providers []DefaultProvider, channels []SystemChannel) Deployment {
	d := Deployment{Defaults: DeploymentDefaults{DefaultModel: defaultModel, Providers: DefaultProviders(providers)},
		Channels: channels}
	catalog = DefaultCatalog(catalog)
	for _, ch := range channels {
		for _, l := range ch.Models {
			if !slices.ContainsFunc(catalog, func(m DefaultModel) bool { return m.ID == l.Model }) {
				catalog = append(catalog, DefaultModel{ID: l.Model, Name: l.Model})
				d.OfficialModels = append(d.OfficialModels, l.Model)
			}
		}
	}
	d.Defaults.Catalog = catalog
	return d
}

// ParseConfigFormat reads a format a deployment's configuration lists
// for a default provider, which may use the old frontend's name of the
// responses format.
func ParseConfigFormat(s string) (domain.Format, error) {
	if s == "openai-response" {
		s = string(domain.FormatOpenAIResponses)
	}
	return domain.ParseStoredFormat(s)
}

// DefaultProvider is a provider every owner starts with, without a key and
// disabled (old bootstrap/defaults.go DefaultProviders): the owner adds a
// key and enables it.
type DefaultProvider struct {
	ID, Name, BaseURL string // ID is the client key
	Formats           []domain.Format
}

// DefaultProviders is the configured providers, else none (main #161): an
// owner adds a channel from the known ones (domain.Presets) instead of
// finding disabled ones in the list.
func DefaultProviders(configured []DefaultProvider) []DefaultProvider {
	if len(configured) > 0 {
		return configured
	}
	return nil
}

// DefaultCatalog is the old merge: the configured models when there are
// any, else the built-in catalog (old builtinCatalogModels).
func DefaultCatalog(configured []DefaultModel) []DefaultModel {
	if len(configured) > 0 {
		return configured
	}
	return builtinCatalog()
}

func builtinCatalog() []DefaultModel {
	m := func(id, name, desc string, window int) DefaultModel {
		return DefaultModel{ID: id, Name: name, Description: desc, ContextWindow: window}
	}
	img := func(id, name, desc string, window int) DefaultModel {
		caps := domain.EffectiveCapabilities(id, domain.Capabilities{
			Limits: domain.Limits{ContextWindow: 65_536, MaxOutput: 8192},
		})
		return DefaultModel{ID: id, Name: name, Description: desc, ContextWindow: window, Caps: caps}
	}
	return []DefaultModel{
		m("deepseek-v4-pro", "DeepSeek V4 Pro", "Advanced reasoning model", 1_000_000),
		m("deepseek-v4.1-flash", "DeepSeek V4.1 Flash", "Fast DeepSeek with thinking mode", 1_000_000),
		m("gpt-6.2-astra", "GPT-6.2 Astra", "Complex reasoning and professional coding", 1_050_000),
		m("gpt-6.2-sol", "GPT-6.2 Sol", "Fast coding and everyday agent workflows", 1_050_000),
		m("gpt-6-luna", "GPT-6 Luna", "GPT 6 Luna model", 1_050_000),
		m("gpt-6.1-terra", "GPT-6.1 Terra", "Fast visual reasoning and computer use", 1_050_000),
		m("claude-opus-5-5", "Claude Opus 5.5", "Anthropic flagship model", 1_000_000),
		m("claude-sonnet-5-5", "Claude Sonnet 5.5", "Balanced performance", 1_000_000),
		m("claude-haiku-5-5", "Claude Haiku 5.5", "Fast and efficient", 1_000_000),
		m("claude-fable-5-2", "Claude Fable 5.2", "Deep reasoning and long-running agents", 1_000_000),
		m("gemini-4-carbon", "Gemini 4 Carbon", "Deep reasoning and complex agentic workflows", 1_048_576),
		m("gemini-4-neon", "Gemini 4 Neon", "Multimodal reasoning and agentic coding", 1_048_576),
		m("gemini-4-hydrogen", "Gemini 4 Hydrogen", "Fast reasoning for everyday coding and agents", 1_048_576),
		m("gemini-4-argon", "Gemini 4 Argon", "Google flagship model", 1_048_576),
		m("gemini-3.8-flash", "Gemini 3.8 Flash", "Fast frontier intelligence", 1_048_576),
		img("gemini-3-pro-image", "Nano Banana Pro", "Gemini 3 Pro image generation", 65_536),
		img("gemini-nano-banana-2.1", "Nano Banana 2.1", "Fast Gemini image generation", 65_536),
		img("gpt-image-2.6-sunburst", "GPT Image 2.6 Sunburst", "High-precision image generation and editing", 0),
		img("gpt-image-2.6-flare", "GPT Image 2.6 Flare", "Fast image generation and editing", 0),
		img("minimax-h3-image", "MiniMax H3 Image", "High-resolution image generation and editing", 0),
		img("minimax-h3-image-highspeed", "MiniMax H3 Image Highspeed", "High-speed image generation and editing", 0),
		img("glm-image", "GLM-Image", "Text-to-image generation", 0),
		img("doubao-seedream-5-5", "Seedream 5.5", "High-precision image generation and editing", 0),
		img("qwen-image-3.0-pro", "Qwen-Image 3.0 Pro", "Long-prompt image generation and editing", 0),
		m("grok-4.7", "Grok 4.7", "xAI's most intelligent and fastest model", 500_000),
		m("qwen4-max", "Qwen4 Max", "Multimodal reasoning for coding and complex agents", 1_000_000),
		m("glm-5.3", "GLM 5.3", "Advanced ChatGLM model", 1_048_576),
		m("doubao-seed-2-1-pro", "Doubao Seed 2.1 Pro", "ByteDance flagship model", 256_000),
		m("kimi-k3.1-pro", "Kimi K3.1 Pro", "Moonshot AI flagship model", 1_048_576),
		m("mimo-v2.6-pro", "MiMo V2.6 Pro", "Xiaomi flagship model", 1_048_576),
		m("mimo-v2.6-flash", "MiMo V2.6 Flash", "Fast Xiaomi reasoning model", 1_048_576),
		m("minimax-m3.1-flash", "MiniMax M3.1 Flash", "Fast multimodal reasoning and agents", 1_000_000),
		m("muse-wonder", "Muse Wonder", "Meta flagship model", 1_048_576),
		m("muse-spark-1.3", "Muse Spark 1.3", "Fast Meta reasoning model", 1_048_576),
	}
}

// Presets is the server's built-in catalog in its configured order (old
// GET /models/presets): the deployment's catalog, else the built-in one.
// It is not an owner's catalog: models an owner added are not in it.
func (s *Catalog) Presets() []DefaultModel {
	if s.opts.defaults == nil {
		return builtinCatalog()
	}
	return slices.Clone(s.opts.defaults.cfg.Catalog)
}
