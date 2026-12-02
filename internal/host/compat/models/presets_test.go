package models

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// presetCatalog answers Presets; the handler calls nothing else.
type presetCatalog struct {
	catalog
	presets []modelapp.DefaultModel
}

func (c presetCatalog) Presets() []modelapp.DefaultModel { return c.presets }

// Old TestModelHandlerPresets: id, name, description, context_window
// (omitted at 0) and the family's official ladder, null for no family, in
// the configured order; the deployment channels' own models are left out.
func TestListPresets(t *testing.T) {
	tests := []struct {
		name     string
		presets  []modelapp.DefaultModel
		official []string
		want     string
	}{
		{"none", nil, nil, `[]`},
		{"configured order", []modelapp.DefaultModel{
			{ID: "z-model", Name: "Z"},
			{ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", Description: "Advanced reasoning model", ContextWindow: 1_000_000},
		}, nil, `[{"id":"z-model","name":"Z","description":"","official_thinking_levels":null,"modalities":{"in":null,"out":["text"]},"supports_tools":true,"official_image_capabilities":null},` +
			`{"id":"deepseek-v4-pro","name":"DeepSeek V4 Pro","description":"Advanced reasoning model","context_window":1000000,"official_thinking_levels":["off","low","high","max"],"modalities":{"in":null,"out":["text"]},"supports_tools":true,"official_image_capabilities":null}]`},
		{"official models left out", []modelapp.DefaultModel{{ID: "a", Name: "A"}, {ID: "only-official", Name: "only-official"}},
			[]string{"only-official"}, `[{"id":"a","name":"A","description":"","official_thinking_levels":null,"modalities":{"in":null,"out":["text"]},"supports_tools":true,"official_image_capabilities":null}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &deps{catalog: presetCatalog{presets: tt.presets}, officialModel: set(tt.official)}
			rec := httptest.NewRecorder()
			d.listPresets(rec, httptest.NewRequest(http.MethodGet, "/v1/models/presets", nil))
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != tt.want {
				t.Fatalf("presets = %d %s\nwant %s", rec.Code, got, tt.want)
			}
		})
	}
}
