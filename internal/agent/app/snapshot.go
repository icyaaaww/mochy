package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// ErrInvalidSnapshot reports bytes that are not an encoded RunConfig of a
// known version, or a malformed skill pin.
var ErrInvalidSnapshot = errors.New("agent: invalid run config snapshot")

// snapshotVersion is the schema version of the encoded RunConfig.
const snapshotVersion = 1

type snapshotWire struct {
	V            int                  `json:"v"`
	Source       refWire              `json:"source"`
	Name         string               `json:"name,omitempty"`
	Instructions string               `json:"instructions,omitempty"`
	Model        string               `json:"model"`
	Thinking     kernel.ThinkingLevel `json:"thinking"`
	Mode         string               `json:"mode"`
	ToolGroups   []string             `json:"tool_groups,omitempty"`
	Skills       []pinWire            `json:"skills,omitempty"`
	Presets      []tool.Preset        `json:"presets,omitempty"`
}

type refWire struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type pinWire struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Source       string `json:"source"`
	Hash         string `json:"hash"`
	AllowedTools string `json:"allowed_tools,omitempty"`
	NoModel      bool   `json:"no_model_invocation,omitempty"`
	Body         string `json:"body,omitempty"`
}

// EncodeRunConfig is the snapshot run persists as opaque bytes.
func EncodeRunConfig(c domain.RunConfig) ([]byte, error) {
	w := snapshotWire{
		V:            snapshotVersion,
		Source:       refWire{Kind: string(c.Source.Kind), ID: string(c.Source.ID), Version: c.Source.Version},
		Name:         c.Name,
		Instructions: c.Instructions, Model: string(c.Model), Thinking: c.Thinking,
		Mode: string(c.Mode), ToolGroups: c.ToolGroups, Presets: c.Presets,
	}
	for _, p := range c.Skills {
		w.Skills = append(w.Skills, pinWire{string(p.Name), p.Description, string(p.Source), string(p.Hash), p.AllowedTools, p.NoModelInvocation, p.Body})
	}
	return json.Marshal(w)
}

// upcasts rewrites a snapshot of version v into one of v+1. Runs reuse
// their last run's snapshot on continue and wake, so a bump of
// snapshotVersion adds the upcast from the version it replaces.
var upcasts = map[int]func(snapshot []byte) ([]byte, error){}

// DecodeRunConfig is the exact inverse of EncodeRunConfig; a snapshot of
// an older version is upcast to snapshotVersion first.
func DecodeRunConfig(snapshot []byte) (domain.RunConfig, error) {
	for {
		var h struct {
			V int `json:"v"`
		}
		if err := json.Unmarshal(snapshot, &h); err != nil {
			return domain.RunConfig{}, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
		}
		if h.V == snapshotVersion {
			break
		}
		up, ok := upcasts[h.V]
		if !ok {
			return domain.RunConfig{}, fmt.Errorf("%w: version %d", ErrInvalidSnapshot, h.V)
		}
		var err error
		if snapshot, err = up(snapshot); err != nil {
			return domain.RunConfig{}, fmt.Errorf("%w: version %d: %w", ErrInvalidSnapshot, h.V, err)
		}
	}
	var w snapshotWire
	if err := json.Unmarshal(snapshot, &w); err != nil {
		return domain.RunConfig{}, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	c := domain.RunConfig{
		Source:       domain.PresetRef{Kind: domain.RefKind(w.Source.Kind), ID: domain.PresetID(w.Source.ID), Version: w.Source.Version},
		Name:         w.Name,
		Instructions: w.Instructions, Model: domain.CatalogModelID(w.Model), Thinking: w.Thinking,
		Mode: domain.Mode(w.Mode), ToolGroups: w.ToolGroups, Presets: w.Presets,
	}
	for _, p := range w.Skills {
		c.Skills = append(c.Skills, domain.SkillPin{
			Name: domain.SkillName(p.Name), Description: p.Description,
			Source: domain.SkillSource(p.Source), Hash: domain.ContentHash(p.Hash), AllowedTools: p.AllowedTools,
			NoModelInvocation: p.NoModel, Body: p.Body,
		})
	}
	return c, nil
}

// SelectionOf maps the tool-facing part of a RunConfig into tool.Selection.
// A skill's allowed-tools is metadata and limits nothing (old
// biz/skill.go: parsed, never enforced).
func SelectionOf(c domain.RunConfig) tool.Selection {
	sel := tool.Selection{Mode: string(c.Mode), Groups: c.ToolGroups, Presets: c.Presets}
	if len(c.Skills) == 0 {
		return sel
	}
	sel.SkillPins = make(map[string]string, len(c.Skills))
	for _, p := range c.Skills {
		sel.SkillPins[string(p.Name)] = encodePin(p)
	}
	return sel
}

// PinnedSkills returns the pins of sel in name order, each with the
// description frozen at admission. A pin written before descriptions were
// kept has an empty one.
func PinnedSkills(sel tool.Selection) ([]domain.SkillPin, error) {
	out := make([]domain.SkillPin, 0, len(sel.SkillPins))
	for name, raw := range sel.SkillPins {
		p, err := decodePin(domain.SkillName(name), raw)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b domain.SkillPin) int { return strings.Compare(string(a.Name), string(b.Name)) })
	return out, nil
}

// pinJSON is the pin string: the source, hash, frozen description, whether
// the model is not to be offered it, and frozen body.
type pinJSON struct {
	Source      string `json:"s"`
	Hash        string `json:"h"`
	Description string `json:"d,omitempty"`
	NoModel     bool   `json:"n,omitempty"`
	Body        string `json:"b,omitempty"`
}

func encodePin(p domain.SkillPin) string {
	b, _ := json.Marshal(pinJSON{string(p.Source), string(p.Hash), p.Description, p.NoModelInvocation, p.Body}) // strings and a bool always encode
	return string(b)
}

// decodePin reads a JSON pin, or the earlier "source:hash" form.
func decodePin(name domain.SkillName, s string) (domain.SkillPin, error) {
	var w pinJSON
	if err := json.Unmarshal([]byte(s), &w); err != nil {
		var ok bool
		w.Source, w.Hash, ok = strings.Cut(s, ":")
		if !ok {
			w.Hash = ""
		}
	}
	if w.Hash == "" || (w.Source != string(domain.SourceGlobal) && w.Source != string(domain.SourceUser)) {
		return domain.SkillPin{}, fmt.Errorf("%w: skill pin %q", ErrInvalidSnapshot, s)
	}
	return domain.SkillPin{Name: name, Description: w.Description, Source: domain.SkillSource(w.Source),
		Hash: domain.ContentHash(w.Hash), NoModelInvocation: w.NoModel, Body: w.Body}, nil
}
