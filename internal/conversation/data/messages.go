package data

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// AppendMessages converts nodes to the stored format and appends them to b
// in tx under lease, through the AppendEntries rules; facts receives the
// MessageCommitted. When any node fails
// to convert nothing is written. Unregistered Extra keys are dropped and
// counted in the registry.
func (s *Store) AppendMessages(ctx context.Context, tx store.Tx, facts app.FactSink, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef, nodes []msg.Node) ([]wire.Committed, kernel.Seq, error) {
	entries := make([]wire.Entry, len(nodes))
	for i, n := range nodes {
		w, err := msg.ToWire(s.reg, n)
		if err != nil {
			return nil, 0, err
		}
		entries[i] = w
	}
	return app.NewAppendEntries().Do(ctx, s.Bind(tx, facts), b, expected, lease, entries)
}

// CloseRunIn settles run's open calls on b and appends failure, in tx; see
// app.CloseRunIn.
func (s *Store) CloseRunIn(ctx context.Context, tx store.Tx, facts app.FactSink, b kernel.BranchID, run kernel.RunID, lease kernel.LeaseRef, expected kernel.Seq, status wire.ToolStatus, failure *wire.Failure, nodeID kernel.NodeID) ([]kernel.Pos, kernel.Seq, error) {
	return app.CloseRunIn(ctx, s.Bind(tx, facts), b, run, lease, expected, status, failure, nodeID)
}
