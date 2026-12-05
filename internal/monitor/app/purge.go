package app

import (
	"context"

	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
)

// purgeBatch bounds the rows one purge Tx deletes.
const purgeBatch = 500

// Purge deletes the closed monitors that ended over
// domain.ListEndedWithin ago, one bounded Tx at a time, until a Tx finds
// less than a batch or ctx ends. Nothing reads such a row: no list shows
// it, its monitor.fire item has ended (closed), and a replay of the call
// that created it is long past; a stop of it finds no monitor. So a
// conversation's monitors, their prompts and commands, go about a day
// after they end, well before the conversation's own permanent delete. A
// row whose item has not closed it yet, its close claim not run while the
// process was down, waits for that close.
func (s *Service) Purge(ctx context.Context) error {
	before := s.now().Add(-domain.ListEndedWithin)
	for {
		var n int
		err := s.d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			deleted, err := s.d.Bind(tx).PurgeEnded(before, purgeBatch)
			tx.OnCommit(func() { n = deleted })
			return err
		})
		if err != nil || n < purgeBatch {
			return err
		}
	}
}
