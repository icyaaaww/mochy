package scenario

// DefaultModels fixes the catalog both systems start with, keeping the
// differential scenarios stable when the production inventory changes.
func DefaultModels() []any {
	model := func(id, name, description string, window int) any {
		return map[string]any{"id": id, "name": name, "description": description, "context_window": window}
	}
	return []any{
		model("deepseek-v4-pro", "DeepSeek V4 Pro", "Advanced reasoning model", 1_000_000),
		model("deepseek-v4.1-flash", "DeepSeek V4.1 Flash", "Fast DeepSeek with thinking mode", 1_000_000),
		model("gpt-6-astra", "GPT-6 Astra", "OpenAI flagship model", 1_050_000),
		model("gpt-6-luna", "GPT-6 Luna", "GPT 6 Luna model", 1_050_000),
		model("gpt-6.1-sol", "GPT-6.1 Sol", "GPT 6.1 Sol model", 1_050_000),
		model("gpt-5.6-terra", "GPT-5.6 Terra", "GPT 5.6 Terra model", 1_050_000),
		model("claude-opus-5-5", "Claude Opus 5.5", "Anthropic flagship model", 1_000_000),
		model("claude-sonnet-5-5", "Claude Sonnet 5.5", "Balanced performance", 1_000_000),
		model("claude-haiku-5-5", "Claude Haiku 5.5", "Fast and efficient", 1_000_000),
		model("claude-fable-5-1", "Claude Fable 5.1", "Creative writing specialist", 1_000_000),
		model("gemini-4-argon", "Gemini 4 Argon", "Google flagship model", 1_048_576),
		model("gemini-3.8-flash", "Gemini 3.8 Flash", "Fast frontier intelligence", 1_048_576),
		model("gemini-3-pro-image", "Nano Banana Pro", "Gemini 3 Pro image generation", 65_536),
		model("gemini-nano-banana-2.1", "Nano Banana 2.1", "Fast Gemini image generation", 65_536),
		model("grok-4.7", "Grok 4.7", "xAI's most intelligent and fastest model", 500_000),
		model("qwen3.8-max", "Qwen 3.8 Max", "Alibaba flagship model", 1_000_000),
		model("glm-5.3", "GLM 5.3", "Advanced ChatGLM model", 1_048_576),
		model("doubao-seed-2-1-pro", "Doubao Seed 2.1 Pro", "ByteDance flagship model", 256_000),
		model("kimi-k3", "Kimi K3", "Moonshot AI K3 model", 1_048_576),
		model("mimo-v2.6-pro", "MiMo V2.6 Pro", "Xiaomi flagship model", 1_048_576),
		model("mimo-v2.6-flash", "MiMo V2.6 Flash", "Fast Xiaomi reasoning model", 1_048_576),
		model("minimax-m3", "MiniMax M3", "Advanced multimodal model", 1_000_000),
		model("muse-wonder", "Muse Wonder", "Meta flagship model", 1_048_576),
		model("muse-spark-1.3", "Muse Spark 1.3", "Fast Meta reasoning model", 1_048_576),
	}
}
