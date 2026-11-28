package protocol_test

import (
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// nativeFormats are the formats protocol speaks with a vendor's own SDK.
var nativeFormats = []domain.Format{domain.FormatAnthropic, domain.FormatGoogle, domain.FormatOpenAIResponses}

// nativeCfg is a plain client of f.
func nativeCfg(f domain.Format) app.ModelConfig {
	switch f {
	case domain.FormatGoogle:
		return app.ModelConfig{Upstream: "gemini-3.8-flash"}
	case domain.FormatOpenAIResponses:
		return app.ModelConfig{Upstream: "gpt-test"}
	}
	return claudeCfg("claude-opus-5-5", "", false)
}
