package domain

import (
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// MemorySettings is one owner's memory_enabled switch and the model that
// extracts and consolidates their memory; an empty model means the fallback.
type MemorySettings struct {
	owner   kernel.OwnerID
	enabled bool
	model   string
}

// NewSettings is the switch of an owner without a row: off, no model.
func NewSettings(o kernel.OwnerID) MemorySettings { return MemorySettings{owner: o} }

// RestoreSettings rebuilds stored settings.
func RestoreSettings(o kernel.OwnerID, enabled bool, model string) MemorySettings {
	return MemorySettings{owner: o, enabled: enabled, model: model}
}

func (s MemorySettings) Owner() kernel.OwnerID { return s.owner }
func (s MemorySettings) Enabled() bool         { return s.enabled }
func (s MemorySettings) Model() string         { return s.model }

// SetEnabled turns the switch; changed is false when it already had that
// value, and then nothing is written.
func (s MemorySettings) SetEnabled(on bool) (next MemorySettings, changed bool) {
	if s.enabled == on {
		return s, false
	}
	s.enabled = on
	return s, true
}

// SetModel names the memory model, trimmed; "" clears it. changed is false
// when the name is already stored, and then nothing is written.
func (s MemorySettings) SetModel(name string) (next MemorySettings, changed bool) {
	name = strings.TrimSpace(name)
	if s.model == name {
		return s, false
	}
	s.model = name
	return s, true
}
