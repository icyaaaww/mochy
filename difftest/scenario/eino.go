package scenario

import "maps"

// EinoConfig is the eino block both systems start from: one channel to
// upstream under apiKey, the pinned default model, providers and catalog.
// channel adds keys to the channel, for a deployment's own settings.
func EinoConfig(upstream, apiKey string, channel map[string]any) map[string]any {
	ch := map[string]any{"id": "difftest", "name": "difftest", "format": "openai", "base_url": upstream,
		"api_key": apiKey, "models": []any{map[string]any{"id": Model}}}
	maps.Copy(ch, channel)
	return map[string]any{"default_model": Model, "channels": []any{ch},
		"default_providers": DefaultProviders(), "default_models": DefaultModels()}
}
