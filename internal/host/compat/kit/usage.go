package kit

import "github.com/mochyai/mochy/internal/msg/wire"

// Usage is eino's TokenUsage JSON, the round usage the old client reads
// in history's response_meta.usage and in the stream's message_usage.
type Usage struct {
	PromptTokens       int `json:"prompt_tokens"`
	PromptTokenDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_token_details"`
	CompletionTokens        int `json:"completion_tokens"`
	TotalTokens             int `json:"total_tokens"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens,omitempty"`
	} `json:"completion_token_details"`
	GeneratedImages int `json:"generated_images,omitempty"`
}

// UsageOf is u in the old shape.
func UsageOf(u wire.TokenUsage) Usage {
	var out Usage
	out.PromptTokens, out.CompletionTokens, out.TotalTokens = int(u.Input), int(u.Output), int(u.Total)
	out.PromptTokenDetails.CachedTokens, out.PromptTokenDetails.CacheWriteTokens = int(u.CacheRead), int(u.CacheWrite)
	out.CompletionTokensDetails.ReasoningTokens = int(u.Reasoning)
	out.GeneratedImages = int(u.GeneratedImages)
	return out
}
