package domain

// usdPerMTok is a rough blended USD price per million tokens by catalog
// model key, for order-of-magnitude cost estimates on the usage summary,
// not billing; a model it lacks is defaultUSDPerMTok. It is coarse and
// server-owned so every client shows the same numbers (old
// modelPricePerMTok).
var usdPerMTok = map[string]float64{
	"gpt-6.3-astra":          24, // midpoint of $8 input / $40 output per MTok
	"gpt-6.1-sol":            6,  // midpoint of $2 input / $10 output per MTok
	"claude-sonnet-5-5":      6,  // midpoint of $2 input / $10 output per MTok
	"gpt-5.5":                10,
	"gpt-5.4-mini":           1,
	"claude-opus-4-8":        15,
	"claude-opus-5":          15,
	"claude-opus-5-5":        12, // midpoint of $4 input / $20 output per MTok
	"claude-sonnet-5":        3,
	"claude-haiku-4-5":       1,
	"claude-haiku-5-5":       0.3, // midpoint of $0.1 input / $0.5 output per MTok
	"gemini-3.1-pro-preview": 7,
	"gemini-4-argon":         6, // midpoint of $2 input / $10 output per MTok
	"gemini-3.5-flash":       0.3,
	"gemini-3.6-flash":       4.5,
	"gemini-3.7-flash":       4.5,
	"gemini-3.8-flash":       4.5, // Retain the predecessor's coarse estimate until pricing is refreshed.
	"deepseek-v4-pro":        1,
	"grok-4.5":               5,
	"grok-4.6":               5,
	"grok-4.7":               4, // midpoint of $2 input / $6 output per MTok
	"qwen3.7-max":            2,
	"qwen3.8-max-preview":    0.34,
	"qwen3.8-max":            0.34,
	"glm-5.2":                1,
	"glm-5.3":                1,
	"glm-5.4":                1,
	"minimax-m4":             1.95, // midpoint of $0.80 input / $3.10 output per MTok
	"kimi-k2.6":              1,
	"muse-spark-1.3":         2.75, // midpoint of $1.25 input / $4.25 output per MTok
	"muse-wonder":            12,   // midpoint of $4 input / $20 output per MTok
}

const defaultUSDPerMTok = 2.0

// EstimateUSD is a rough cost of total tokens of model, prompt and output
// together.
func EstimateUSD(model string, total int64) float64 {
	rate, ok := usdPerMTok[model]
	if !ok {
		rate = defaultUSDPerMTok
	}
	return float64(total) / 1_000_000 * rate
}
