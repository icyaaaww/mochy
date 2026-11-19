package domain

import "github.com/mochyai/mochy/internal/kernel"

// MemorySettings is one owner's memory_enabled switch.
type MemorySettings struct {
	owner   kernel.OwnerID
	enabled bool
}

// NewSettings is the switch of an owner without a row: off.
func NewSettings(o kernel.OwnerID) MemorySettings { return MemorySettings{owner: o} }

// RestoreSettings rebuilds a stored switch.
func RestoreSettings(o kernel.OwnerID, enabled bool) MemorySettings {
	return MemorySettings{owner: o, enabled: enabled}
}

func (s MemorySettings) Owner() kernel.OwnerID { return s.owner }
func (s MemorySettings) Enabled() bool         { return s.enabled }

// SetEnabled turns the switch; changed is false when it already had that
// value, and then nothing is written.
func (s MemorySettings) SetEnabled(on bool) (next MemorySettings, changed bool) {
	if s.enabled == on {
		return s, false
	}
	s.enabled = on
	return s, true
}
