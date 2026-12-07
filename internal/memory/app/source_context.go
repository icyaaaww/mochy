package app

import (
	"context"
	"strings"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

const (
	// baselineInitialPage and baselineMaxPage bound doubling backward pages
	// when resolving the active ContextEpoch/ContextDelta baseline.
	baselineInitialPage = 32
	baselineMaxPage     = 256
)

type scannedControl struct {
	isEpoch         bool
	instructions    string
	setInstructions *string
	text            string
}

// resolveSourceContext walks backwards from {branch, max(anchorSeq, 1)} along
// the authorized path (crossing fork boundaries onto ancestors) with doubling
// pages until the latest non-superseded ContextEpoch is found, then folds the
// compact control entries oldest-to-newest into a domain.SourceContext.
//
// This matches foreground FoldContext / CurrentEpoch / InstructionsHashScan:
// ordinary wire.Node payloads are dropped at the end of each page so long
// epoch-less branches stay O(1) in retained non-control entries, while tracking
// whether any non-superseded RoleAssistant or RoleTool turn existed before the
// anchor.
func resolveSourceContext(ctx context.Context, br convapp.BranchRepo, owner kernel.OwnerID, branch kernel.BranchID, anchorSeq kernel.Seq) (domain.SourceContext, error) {
	cursor, err := convapp.NewReadHistory(br).From(ctx, owner, branch, wire.NodeRef{
		Branch: branch,
		Seq:    max(anchorSeq, 1),
	})
	if err != nil {
		return domain.SourceContext{}, err
	}

	var (
		controls          []scannedControl // newest-to-oldest during backward scan
		foundEpoch        bool
		hasPriorModelTurn bool
	)
	for size := baselineInitialPage; ; size = min(size*2, baselineMaxPage) {
		page, next, err := cursor.Read(ctx, size)
		if err != nil {
			return domain.SourceContext{}, err
		}
		if len(page) == 0 {
			break
		}
		for i := len(page) - 1; i >= 0; i-- {
			e := page[i]
			if isSupersededEntry(e.Entry) {
				continue
			}
			if ep, ok := wire.ContextEpochOf(e.Entry); ok {
				controls = append(controls, scannedControl{
					isEpoch:      true,
					instructions: ep.Instructions,
					text:         frozenContextText(e.Entry),
				})
				foundEpoch = true
				break
			}
			if d, ok := wire.ContextDeltaOf(e.Entry); ok {
				controls = append(controls, scannedControl{
					setInstructions: d.SetInstructions,
					text:            frozenContextText(e.Entry),
				})
				continue
			}
			if isModelTurnEntry(e.Entry) {
				hasPriorModelTurn = true
			}
		}
		if foundEpoch || next == nil {
			break
		}
	}

	sc := domain.SourceContext{HasPriorModelTurn: hasPriorModelTurn}
	for i := len(controls) - 1; i >= 0; i-- {
		c := controls[i]
		if c.isEpoch {
			sc.Instructions = c.instructions
			sc.LeadingTexts = nil
			if c.text != "" {
				sc.LeadingTexts = []string{c.text}
			}
			sc.HasEpoch = true
			continue
		}
		if c.setInstructions != nil {
			sc.Instructions = *c.setInstructions
		}
		if c.text != "" {
			sc.LeadingTexts = append(sc.LeadingTexts, c.text)
		}
	}
	return sc, nil
}

// hoistTurn1Epoch handles the Turn-1 physical log order (seq=2 first user
// message -> seq=3 initial ContextEpoch -> seq=4 first assistant/tool turn):
// when neither a baseline epoch nor any prior assistant/tool turn preceded the
// window, it hoists the first non-legacy_baseline ContextEpoch appearing
// before the first non-superseded assistant or tool node and records its exact
// HoistedRef so the body skips duplicating it.
func hoistTurn1Epoch(baseline *domain.SourceContext, slices ...[]convdomain.PhysicalEntry) {
	if baseline.HasEpoch || baseline.HasPriorModelTurn {
		return
	}
	for _, list := range slices {
		for _, e := range list {
			if isSupersededEntry(e.Entry) {
				continue
			}
			if isModelTurnEntry(e.Entry) {
				return
			}
			if ep, ok := wire.ContextEpochOf(e.Entry); ok {
				if ep.Reason == wire.EpochReasonLegacyBaseline {
					return
				}
				baseline.Instructions = ep.Instructions
				baseline.LeadingTexts = nil
				if txt := frozenContextText(e.Entry); txt != "" {
					baseline.LeadingTexts = []string{txt}
				}
				baseline.HasEpoch = true
				baseline.HoistedRef = e.Ref
				return
			}
		}
	}
}

// frozenContextText returns the model-visible frozen prose of a native or
// legacy context entry, strictly excluding ContextEpoch.MemoryFragments.
func frozenContextText(e wire.Entry) string {
	switch c := e.(type) {
	case wire.ContextEpochEntry:
		return strings.TrimSpace(c.Text)
	case wire.ContextDeltaEntry:
		return strings.TrimSpace(c.Text)
	case wire.Node:
		if c.Superseded || c.Role != wire.RoleInjection {
			return ""
		}
		if c.ContextEpoch == nil && c.ContextDelta == nil {
			return ""
		}
		var parts []string
		for _, p := range c.Parts {
			if t, ok := p.(wire.Text); ok && strings.TrimSpace(t.Text) != "" {
				parts = append(parts, t.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

func isSupersededEntry(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && n.Superseded
}

func isModelTurnEntry(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && !n.Superseded && (n.Role == wire.RoleAssistant || n.Role == wire.RoleTool)
}

func isDisplayedEntry(e wire.Entry) bool {
	if isSupersededEntry(e) {
		return false
	}
	if wire.IsContextEntry(e) {
		return true
	}
	if n, ok := e.(wire.Node); ok {
		return len(domain.MessageEvidence(n)) > 0
	}
	return false
}

func isSubstantiveNode(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && !n.Superseded && !wire.IsContextEntry(n)
}

func extractTransition(e convdomain.PhysicalEntry, hoistedRef wire.NodeRef, curInstr *string) (domain.ContextTransition, bool) {
	if isSupersededEntry(e.Entry) || (hoistedRef != (wire.NodeRef{}) && e.Ref == hoistedRef) {
		return domain.ContextTransition{}, false
	}
	if ep, ok := wire.ContextEpochOf(e.Entry); ok {
		changed := ep.Instructions != *curInstr
		*curInstr = ep.Instructions
		txt := frozenContextText(e.Entry)
		if !changed && txt == "" {
			return domain.ContextTransition{}, false
		}
		return domain.ContextTransition{
			Ref:                 e.Ref,
			Text:                txt,
			InstructionsChanged: changed,
			NewInstructions:     ep.Instructions,
		}, true
	}
	if d, ok := wire.ContextDeltaOf(e.Entry); ok {
		changed := d.SetInstructions != nil
		newInstr := ""
		if changed {
			newInstr = *d.SetInstructions
			*curInstr = newInstr
		}
		txt := frozenContextText(e.Entry)
		if !changed && txt == "" {
			return domain.ContextTransition{}, false
		}
		return domain.ContextTransition{
			Ref:                 e.Ref,
			Text:                txt,
			InstructionsChanged: changed,
			NewInstructions:     newInstr,
		}, true
	}
	return domain.ContextTransition{}, false
}

func stampEvidence(out []domain.Evidence, e convdomain.PhysicalEntry) []domain.Evidence {
	for i := range out {
		out[i].Seq = e.Ref.Seq
		out[i].At = e.At
	}
	return out
}

func entryEvidence(e convdomain.PhysicalEntry, hoistedRef wire.NodeRef, curInstr *string, instrTokenLimit int) []domain.Evidence {
	var out []domain.Evidence
	if tr, ok := extractTransition(e, hoistedRef, curInstr); ok {
		out = domain.TransitionEvidence(tr, instrTokenLimit)
	} else if n, ok := e.Entry.(wire.Node); ok {
		out = domain.MessageEvidence(n)
	}
	return stampEvidence(out, e)
}
