package domain

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/kernel"
)

//go:embed preset/models.json
var embeddedModelsJSON string

// EmbeddedModelsJSON is the immutable compile-time built-in models.json payload.
var EmbeddedModelsJSON = embeddedModelsJSON

// BuiltinModel is one built-in catalog entry loaded from models.json.
type BuiltinModel struct {
	ID            string
	Name          string
	Description   string
	ContextWindow int
}

// ModelBundle is a validated, immutable snapshot of the built-in model catalog,
// thinking family rules, and official image capability registry.
type ModelBundle struct {
	catalog    []BuiltinModel
	families   []Family
	imageSpecs map[string]officialImageSpec
}

type modelBundleJSON struct {
	Version          int                      `json:"version"`
	Catalog          []builtinModelJSON       `json:"catalog"`
	ThinkingFamilies []thinkingFamilyJSON     `json:"thinking_families"`
	ImageSpecs       map[string]imageSpecJSON `json:"image_specs"`
}

type builtinModelJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	ContextWindow int    `json:"context_window"`
}

type thinkingFamilyJSON struct {
	Name     string                 `json:"name"`
	Pattern  string                 `json:"pattern"`
	Official []kernel.ThinkingLevel `json:"official"`
	Chat     []kernel.ThinkingLevel `json:"chat,omitempty"`
}

type imageSpecJSON struct {
	Modalities         Modalities     `json:"modalities"`
	SupportsTools      bool           `json:"supports_tools"`
	AspectRatios       []string       `json:"aspect_ratios,omitempty"`
	Resolutions        []string       `json:"resolutions,omitempty"`
	Qualities          []string       `json:"qualities,omitempty"`
	Backgrounds        []string       `json:"backgrounds,omitempty"`
	MaxN               int            `json:"max_n"`
	MaxInputImages     int            `json:"max_input_images"`
	MaxInputImageBytes int            `json:"max_input_image_bytes,omitempty"`
	OmitOutputFormat   bool           `json:"omit_output_format,omitempty"`
	SizeSpec           *ImageSizeSpec `json:"size_spec,omitempty"`
}

var (
	embeddedBundle = mustParseModelBundle([]byte(embeddedModelsJSON))
	liveBundle     atomic.Pointer[ModelBundle]
)

func mustParseModelBundle(raw []byte) *ModelBundle {
	b, err := ParseModelBundle(raw)
	if err != nil {
		panic("model/domain: preset/models.json: " + err.Error())
	}
	return b
}

// ParseModelBundle decodes and validates a models.json payload.
func ParseModelBundle(raw []byte) (*ModelBundle, error) {
	var in modelBundleJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("decode model bundle: %w", err)
	}
	if in.Version != 1 {
		return nil, fmt.Errorf("unsupported model bundle version %d", in.Version)
	}
	if len(in.Catalog) == 0 {
		return nil, fmt.Errorf("model bundle catalog is empty")
	}
	seen := make(map[string]bool, len(in.Catalog))
	catalog := make([]BuiltinModel, 0, len(in.Catalog))
	for i, m := range in.Catalog {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			return nil, fmt.Errorf("catalog[%d]: empty id", i)
		}
		if seen[id] {
			return nil, fmt.Errorf("catalog[%d]: duplicate id %q", i, id)
		}
		if m.ContextWindow < 0 {
			return nil, fmt.Errorf("catalog[%d] (%s): negative context_window %d", i, id, m.ContextWindow)
		}
		seen[id] = true
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		catalog = append(catalog, BuiltinModel{
			ID:            id,
			Name:          name,
			Description:   m.Description,
			ContextWindow: m.ContextWindow,
		})
	}
	families := make([]Family, 0, len(in.ThinkingFamilies))
	for i, f := range in.ThinkingFamilies {
		if strings.TrimSpace(f.Name) == "" {
			return nil, fmt.Errorf("thinking_families[%d]: empty name", i)
		}
		re, err := regexp.Compile(f.Pattern)
		if err != nil {
			return nil, fmt.Errorf("thinking_families[%d] (%s): invalid pattern %q: %w", i, f.Name, f.Pattern, err)
		}
		if err := validateLadder(f.Official); err != nil {
			return nil, fmt.Errorf("thinking_families[%d] (%s): official: %w", i, f.Name, err)
		}
		if len(f.Chat) > 0 {
			if err := validateLadder(f.Chat); err != nil {
				return nil, fmt.Errorf("thinking_families[%d] (%s): chat: %w", i, f.Name, err)
			}
		}
		families = append(families, Family{
			Name:     f.Name,
			match:    re,
			official: slices.Clone(f.Official),
			chat:     slices.Clone(f.Chat),
		})
	}
	specs := make(map[string]officialImageSpec, len(in.ImageSpecs))
	for k, s := range in.ImageSpecs {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			return nil, fmt.Errorf("image_specs: empty key")
		}
		img := ImageCapabilities{
			AspectRatios:       slices.Clone(s.AspectRatios),
			Resolutions:        slices.Clone(s.Resolutions),
			Qualities:          slices.Clone(s.Qualities),
			Backgrounds:        slices.Clone(s.Backgrounds),
			MaxN:               s.MaxN,
			MaxInputImages:     s.MaxInputImages,
			MaxInputImageBytes: s.MaxInputImageBytes,
			OmitOutputFormat:   s.OmitOutputFormat,
			SizeSpec:           s.SizeSpec.clone(),
		}
		mods := Modalities{In: slices.Clone(s.Modalities.In), Out: slices.Clone(s.Modalities.Out)}
		if err := (Capabilities{Modalities: mods, Image: &img}).validate(); err != nil {
			return nil, fmt.Errorf("image_specs[%q]: %w", key, err)
		}
		specs[key] = officialImageSpec{
			modalities:    mods,
			supportsTools: s.SupportsTools,
			image:         img,
		}
	}
	return &ModelBundle{
		catalog:    catalog,
		families:   families,
		imageSpecs: specs,
	}, nil
}

func validateLadder(ls []kernel.ThinkingLevel) error {
	if len(ls) == 0 {
		return fmt.Errorf("empty ladder")
	}
	for _, l := range ls {
		if l.Rank() < 0 {
			return fmt.Errorf("unknown thinking level %q", l)
		}
	}
	return nil
}

func activeBundle() *ModelBundle {
	if b := liveBundle.Load(); b != nil {
		return b
	}
	return embeddedBundle
}

// ApplyModelBundle parses, validates, and atomically installs a new model bundle.
// Invalid payloads leave the currently active bundle untouched.
func ApplyModelBundle(raw []byte) error {
	b, err := ParseModelBundle(raw)
	if err != nil {
		return err
	}
	liveBundle.Store(b)
	return nil
}

// BuiltinModels returns a copy of the currently active built-in catalog entries.
func BuiltinModels() []BuiltinModel {
	return slices.Clone(activeBundle().catalog)
}
