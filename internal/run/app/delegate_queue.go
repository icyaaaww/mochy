package app

import (
	"context"
	"fmt"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// queueReceiptIn settles only this input delivery. The existing child run
// keeps its execution and report route; the receipt never reports its result.
// The inbox item and receipt commit together, so replay cannot enqueue twice.
func (u *Attempts) queueReceiptIn(ctx context.Context, es execapp.Unit, parent domain.Record, st childStep, item string) error {
	name, call := st.call.label()
	id := st.call.Deferred.Exec
	_, lease, err := u.stores.Exec.StartIn(ctx, es, execapp.StartCmd{
		ID: id, Kind: execdomain.KindTool, Parent: kernel.ExecOf(parent.ID),
		Delivery: execdomain.Foreground, Owner: parent.Owner, Branch: parent.Branch,
		RootRun: parent.Lineage.Root, Label: execdomain.Label{Tool: name, Call: call},
	})
	if err != nil {
		return err
	}
	var receipt []byte
	if st.plan.Peer != nil {
		receipt = messageReceipt(st.plan.Branch, item)
	} else {
		receipt = []byte(fmt.Sprintf("status: queued\nsession_id: %s\nitem_id: %s\n\nMessage queued for delivery to the sub-agent at its next tool round. If it finishes first, it is resumed with the message and reports again, so wait for that report before resending.", st.plan.Branch, item))
	}
	return u.stores.Exec.EndTree(ctx, es, id, *lease, execdomain.Outcome{Status: execdomain.Completed},
		execdomain.ResultRef{Inline: receipt})
}
