package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// ErrInvalidSnapshot reports bytes that are not an encoded RunConfig of a
// known version.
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
	SkillNames   []string             `json:"skill_names,omitempty"`
	// LegacySkills decodes snapshots written before SkillNames replaced
	// frozen skill pins; EncodeRunConfig never populates it.
	LegacySkills []legacyPinWire `json:"skills,omitempty"`
}

type refWire struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type legacyPinWire struct {
	Name string `json:"name"`
}

// EncodeRunConfig is the snapshot run persists as opaque bytes.
func EncodeRunConfig(c domain.RunConfig) ([]byte, error) {
	w := snapshotWire{
		V:            snapshotVersion,
		Source:       refWire{Kind: string(c.Source.Kind), ID: string(c.Source.ID), Version: c.Source.Version},
		Name:         c.Name,
		Instructions: c.Instructions, Model: string(c.Model), Thinking: c.Thinking,
		Mode: string(c.Mode), ToolGroups: c.ToolGroups,
	}
	for _, n := range c.SkillNames {
		w.SkillNames = append(w.SkillNames, string(n))
	}
	return json.Marshal(w)
}

// upcasts rewrites a snapshot of version v into one of v+1. Runs reuse
// their last run's snapshot on continue and wake, so a bump of
// snapshotVersion adds the upcast from the version it replaces.
var upcasts = map[int]func(snapshot []byte) ([]byte, error){}

// DecodeRunConfig is the exact inverse of EncodeRunConfig; a snapshot of
// an older version is upcast to snapshotVersion first, and legacy v1
// snapshots carrying frozen "skills" pins extract their skill names.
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
		Mode: domain.Mode(w.Mode), ToolGroups: w.ToolGroups,
	}
	switch {
	case len(w.SkillNames) > 0:
		c.SkillNames = make([]domain.SkillName, 0, len(w.SkillNames))
		for _, n := range w.SkillNames {
			if n != "" {
				c.SkillNames = append(c.SkillNames, domain.SkillName(n))
			}
		}
	case len(w.LegacySkills) > 0:
		c.SkillNames = make([]domain.SkillName, 0, len(w.LegacySkills))
		for _, p := range w.LegacySkills {
			if p.Name != "" {
				c.SkillNames = append(c.SkillNames, domain.SkillName(p.Name))
			}
		}
	}
	return c, nil
}

// SelectionOf maps the tool-facing part of a RunConfig into tool.Selection.
// Selected skill names are sorted so equivalent selections compare equal.
func SelectionOf(c domain.RunConfig) tool.Selection {
	sel := tool.Selection{Mode: string(c.Mode), Groups: slices.Clone(c.ToolGroups)}
	if len(c.SkillNames) == 0 {
		return sel
	}
	sel.Skills = make([]string, len(c.SkillNames))
	for i, n := range c.SkillNames {
		sel.Skills[i] = string(n)
	}
	slices.Sort(sel.Skills)
	return sel
}
