package models

import (
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// presetOut is the old ModelPresetResponse.
type presetOut struct {
	ID                        string                    `json:"id"`
	Name                      string                    `json:"name"`
	Description               string                    `json:"description"`
	ContextWindow             int                       `json:"context_window,omitempty"`
	OfficialThinkingLevels    []kernel.ThinkingLevel    `json:"official_thinking_levels"`
	Modalities                modalitiesOut             `json:"modalities"`
	SupportsTools             bool                      `json:"supports_tools"`
	OfficialImageCapabilities *domain.ImageCapabilities `json:"official_image_capabilities"`
}

// listPresets lists the server's built-in catalog in its configured order,
// each with its family's official ladder (null for none or non-text models).
// The models only the deployment's channels serve are not in it: the old
// presets were the default_models alone.
func (d *deps) listPresets(w http.ResponseWriter, _ *http.Request) {
	out := []presetOut{}
	for _, m := range d.catalog.Presets() {
		if d.officialModel[m.ID] {
			continue
		}
		eff := domain.EffectiveCapabilities(m.ID, m.Caps)
		p := presetOut{
			ID:                        m.ID,
			Name:                      m.Name,
			Description:               m.Description,
			ContextWindow:             m.ContextWindow,
			OfficialThinkingLevels:    domain.OfficialThinkingFor(m.ID, eff),
			Modalities:                modalitiesJSONOf(eff.Modalities),
			SupportsTools:             eff.ToolsSupported(),
			OfficialImageCapabilities: eff.Image,
		}
		out = append(out, p)
	}
	kit.JSON(w, http.StatusOK, out)
}
