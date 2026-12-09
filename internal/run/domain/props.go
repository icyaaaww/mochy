package domain

import (
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
)

// MaintenancePresetID is the trusted built-in preset identifier used for
// background memory maintenance runs. Because it carries BuiltinPrefix and is
// absent from the public built-in catalog, clients cannot forge it and display
// layers already suppress it via IsBuiltinID.
const MaintenancePresetID = agentdomain.BuiltinPrefix + "memory_maintenance"

// RunProperties holds the generic execution properties derived from a run's
// kind and decoded RunConfig snapshot.
type RunProperties struct {
	Hidden bool
	Source agentdomain.PresetRef
}

// RunProps derives generic properties from kind and cfg, providing dual-read
// compatibility between legacy KindMemoryMaintenance rows (whose snapshots may
// predate Hidden and Source) and generic Hidden runs.
func RunProps(kind RunKind, cfg agentdomain.RunConfig) RunProperties {
	props := RunProperties{
		Hidden: cfg.Hidden || kind == KindMemoryMaintenance,
		Source: cfg.Source,
	}
	if props.Source.ID == "" && kind == KindMemoryMaintenance {
		props.Source = agentdomain.PresetRef{
			Kind: agentdomain.RefBuiltin,
			ID:   agentdomain.PresetID(MaintenancePresetID),
		}
	}
	return props
}

// LegacyHiddenRunKinds returns the persisted execution_runs.kind values that
// mark pre-Hidden-field runs as hidden, so lower layers can filter them via
// data-only configuration without referencing memory-specific symbols.
func LegacyHiddenRunKinds() []string {
	return []string{string(KindMemoryMaintenance)}
}
