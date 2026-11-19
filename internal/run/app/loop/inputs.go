package loop

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/agui"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// pending reads the inbox items claimable at a round boundary; what
// waited for a new run was moved into history by the run's admission.
func (a *attempt) pending(ctx context.Context) ([]domain.InputItem, error) {
	items, err := a.d.p.Inputs.Claimable(ctx, a.spec.Branch, inboxdomain.RoundBoundary)
	if err != nil {
		return nil, err
	}
	out := make([]domain.InputItem, len(items))
	for i, it := range items {
		out[i] = domain.InputItem{ID: string(it.ID()), Seq: kernel.Seq(it.Seq())}
	}
	return out, nil
}

// announceAdmitted shows one inbox_delivered per item the run's admission
// moved into history: the delivered user nodes of the run before
// its first own round. Every gen that opens that round shows them again,
// since it voids what the last one showed of it; nothing is stored. The
// attempt owns a alone.
func (a *attempt) announceAdmitted(ctx context.Context) error {
	if a.view.Committed > 0 {
		return nil
	}
	moved := map[inboxdomain.ItemID]int64{}
	for _, n := range a.nodes {
		if id, ok := itemOf(n.Node); ok && n.Origin.Run == a.spec.Run {
			moved[id] = n.Timing.Body.Start
		}
	}
	if len(moved) == 0 {
		return nil
	}
	items, err := a.d.p.Inputs.Claimed(ctx, a.spec.Run)
	if err != nil {
		return fmt.Errorf("admitted inputs: %w", err)
	}
	for _, it := range items {
		at, ok := moved[it.ID()]
		if !ok {
			continue
		}
		entry := inboxapp.StreamEntry(it)
		entry.ContentAt = at
		ev, err := agui.NewCustom(agui.InboxDeliveredName, entry)
		if err != nil {
			return err
		}
		a.emit(ev)
	}
	return nil
}
