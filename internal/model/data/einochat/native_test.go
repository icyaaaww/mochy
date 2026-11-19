package einochat_test

import (
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// nativeFormats are the formats einochat speaks with a vendor's own SDK.
var nativeFormats = []domain.Format{domain.FormatAnthropic, domain.FormatGoogle}

// nativeCfg is a plain client of f.
func nativeCfg(f domain.Format) app.ModelConfig {
	if f == domain.FormatGoogle {
		return app.ModelConfig{Upstream: "gemini-3.8-flash"}
	}
	return claudeCfg("claude-opus-5-5", "", false)
}
