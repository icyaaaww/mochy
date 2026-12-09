package domain

import (
	"testing"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
)

func TestRunPropsDualRead(t *testing.T) {
	t.Parallel()

	legacy := RunProps(KindMemoryMaintenance, agentdomain.RunConfig{})
	if !legacy.Hidden {
		t.Fatalf("KindMemoryMaintenance Hidden = false, want true")
	}
	if legacy.Source.Kind != agentdomain.RefBuiltin || string(legacy.Source.ID) != MaintenancePresetID {
		t.Fatalf("KindMemoryMaintenance fallback Source = %+v, want builtin %q", legacy.Source, MaintenancePresetID)
	}

	generic := RunProps(KindUser, agentdomain.RunConfig{
		Hidden: true,
		Source: agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: agentdomain.PresetID(MaintenancePresetID)},
	})
	if !generic.Hidden {
		t.Fatalf("Hidden RunConfig Hidden = false, want true")
	}
	if generic.Source.Kind != agentdomain.RefBuiltin || string(generic.Source.ID) != MaintenancePresetID {
		t.Fatalf("Hidden RunConfig Source = %+v", generic.Source)
	}

	normal := RunProps(KindUser, agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefUser, ID: "saved-1"},
	})
	if normal.Hidden {
		t.Fatalf("normal KindUser Hidden = true, want false")
	}
	if normal.Source.Kind != agentdomain.RefUser || normal.Source.ID != "saved-1" {
		t.Fatalf("normal Source = %+v", normal.Source)
	}
}
