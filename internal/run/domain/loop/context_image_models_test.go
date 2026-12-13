package loop

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

func TestContextReconcileImageModelsEpochAndDelta(t *testing.T) {
	genSnap := wire.ToolSnapshot{Name: toolsdomain.ToolGenerateImage, Hash: "h-img"}
	readSnap := wire.ToolSnapshot{Name: toolsdomain.ToolRead, Hash: "h-read"}
	snaps := map[string]wire.ToolSnapshot{
		toolsdomain.ToolGenerateImage: genSnap,
		toolsdomain.ToolRead:          readSnap,
	}

	// Inactive generate_image omits ImageModels from Epoch.
	noImg := OpenEpoch(FoldedState{}, wire.EpochReasonInitial, ReconcileInput{
		DesiredTools: []wire.ToolSnapshot{readSnap},
		Snapshots:    snaps,
		Env: wire.EnvState{
			ImageModels: []wire.ImageModelSummary{{ID: "img-a", Name: "Image A", Description: "Fast"}},
		},
	})
	if len(noImg.Folded.ImageModels) != 0 {
		t.Fatalf("inactive generate_image folded = %+v, want empty", noImg.Folded.ImageModels)
	}
	if strings.Contains(wire.ContextText(noImg.Entry), "Available image models") {
		t.Fatalf("inactive generate_image rendered image models: %s", wire.ContextText(noImg.Entry))
	}

	// Active generate_image renders available image models into Epoch.
	epRes := OpenEpoch(FoldedState{}, wire.EpochReasonInitial, ReconcileInput{
		DesiredTools: []wire.ToolSnapshot{genSnap},
		Snapshots:    snaps,
		Env: wire.EnvState{
			ImageModels: []wire.ImageModelSummary{
				{ID: "img-b", Name: "Image B", Description: "Detailed"},
				{ID: "img-a", Name: "Image A"},
			},
		},
	})
	epText := wire.ContextText(epRes.Entry)
	if !strings.Contains(epText, "Available image models") ||
		!strings.Contains(epText, "- img-a: Image A") ||
		!strings.Contains(epText, "- img-b: Image B: Detailed") {
		t.Fatalf("unexpected epoch text:\n%s", epText)
	}
	entries := []wire.PathEntry{{Ref: wire.NodeRef{Branch: "b1", Seq: 1}, Entry: epRes.Entry}}

	// Unchanged image models -> Noop.
	noopRes := PlanDelta(FoldContext(entries), ReconcileInput{
		Entries:      entries,
		DesiredTools: []wire.ToolSnapshot{genSnap},
		Snapshots:    snaps,
		Env: wire.EnvState{
			ImageModels: []wire.ImageModelSummary{
				{ID: "img-a", Name: "Image A"},
				{ID: "img-b", Name: "Image B", Description: "Detailed"},
			},
		},
	})
	if noopRes.Kind != ReconcileNoop {
		t.Fatalf("unchanged kind = %v, want noop", noopRes.Kind)
	}

	// Add img-c, update img-b description, remove img-a -> Delta + Fold.
	deltaRes := PlanDelta(FoldContext(entries), ReconcileInput{
		Entries:      entries,
		DesiredTools: []wire.ToolSnapshot{genSnap},
		Snapshots:    snaps,
		Env: wire.EnvState{
			ImageModels: []wire.ImageModelSummary{
				{ID: "img-b", Name: "Image B", Description: "HD editing"},
				{ID: "img-c", Name: "Image C", Description: "Vector art"},
			},
		},
	})
	if deltaRes.Kind != ReconcileDelta {
		t.Fatalf("changed kind = %v, want delta", deltaRes.Kind)
	}
	deltaText := wire.ContextText(deltaRes.Entry)
	for _, want := range []string{
		"Image models added",
		"- img-c: Image C: Vector art",
		"Image models updated",
		"- img-b: Image B: HD editing",
		"Image models removed (no longer available): img-a.",
	} {
		if !strings.Contains(deltaText, want) {
			t.Fatalf("delta text missing %q:\n%s", want, deltaText)
		}
	}

	entries = append(entries, wire.PathEntry{Ref: wire.NodeRef{Branch: "b1", Seq: 2}, Entry: deltaRes.Entry})
	folded := FoldContext(entries)
	if len(folded.ImageModels) != 2 || folded.ImageModels[0].ID != "img-b" || folded.ImageModels[0].Description != "HD editing" || folded.ImageModels[1].ID != "img-c" {
		t.Fatalf("folded after delta = %+v", folded.ImageModels)
	}
}
