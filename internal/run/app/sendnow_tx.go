package app

import (
	"context"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// release commits send-now in one Tx: it queues the message, then takes
// over the active run under its root's lock: its tool batch in progress
// and its foreground delegations move to the background and its pending
// questions are superseded, and the run's item is woken when this Tx did
// either of the last two (a question the message's Turn superseded
// already woke it). A root
// that ended meanwhile only gets the message, which its end's branch wake
// delivers. A CAS conflict is store.ErrVersionConflict and writes nothing;
// a message it cannot queue is ErrUnsupportedContent, and a
// Key that already queued another request domain.ErrIdempotencyConflict.
func (s Stores) release(ctx context.Context, p ReleasePlan) error {
	return s.inTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error { return s.releaseIn(ctx, l, p) })
}

func (s Stores) releaseIn(ctx context.Context, l *actapp.Listing, p ReleasePlan) error {
	if RecordProps(ctx, nil, p.Run).Hidden {
		return convdomain.ErrBranchNotFound
	}
	tx := l.Tx()
	es := s.Exec.Unit(tx)
	root, err := s.lockRun(ctx, es, p.Run)
	if err != nil {
		return err
	}
	// Read before the message: a Turn queued on the same branch may
	// supersede these questions itself, and the run still wakes for them.
	pending, err := s.Questions().PendingOfRun(ctx, l, p.Run.ID)
	if err != nil {
		return err
	}
	if p.Message != nil {
		if err := s.sendNowIn(ctx, l, root, p); err != nil {
			return err
		}
	}
	if root.IsEnded() {
		return nil
	}
	// The attempt driving the run, in whichever process, moves its tool
	// batch in progress once this commits.
	if err := s.Hints.Publish(tx, loop.SendNowTopic, []byte(root.ID())); err != nil {
		return err
	}
	fg, _, err := s.backgroundForeground(ctx, es, root.ID(), everyChild)
	if err != nil {
		return err
	}
	superseded, err := s.supersede(ctx, l, pending)
	if err != nil || len(fg) == 0 && !superseded {
		return err
	}
	return s.Exec.WakeIn(ctx, s.Exec.Unit(tx), root.ID())
}

// sendNowIn queues the message as a SendNow Turn, keyed by p.Key; a retry of
// the key promotes the stored item instead, and another request under it
// is a conflict.
func (s Stores) sendNowIn(ctx context.Context, l *actapp.Listing, root *execdomain.Execution, p ReleasePlan) error {
	body, err := content(p.Message)
	if err != nil {
		return err
	}
	inbox := s.inbox(l)
	it, inserted, err := s.queueInput(ctx, l, inboxapp.NewItem{
		Owner: root.Placement().Owner, Branch: p.Branch, Kind: inboxdomain.Turn, Mode: inboxdomain.SendNow,
		Content: body, Key: inboxdomain.IdempotencyKey(p.Key),
		RequestHash: p.RequestHash, SentHash: p.SentHash})
	if err != nil || inserted {
		return err
	}
	if !it.SameRequest(p.RequestHash, p.SentHash) {
		return fmt.Errorf("%w: item %s", domain.ErrIdempotencyConflict, it.ID())
	}
	return inboxapp.PromoteIn(ctx, inbox, it.ID())
}

// supersede concludes the run's questions that are still pending as
// superseded by no turn and reports whether it concluded any. A
// Turn just queued on the same branch (or its root) has already superseded
// them and woken the run; that conclusion names the Turn and is kept.
func (s Stores) supersede(ctx context.Context, l *actapp.Listing, pending []inboxapp.Asked) (bool, error) {
	ended := false
	for _, a := range pending {
		done, err := inboxapp.ConcludeIn(ctx, s.Exec, l, a.Question.ID(), a.Question.RootBranch(),
			inboxdomain.Superseded(""))
		if err != nil {
			return false, err
		}
		ended = ended || done
	}
	return ended, nil
}
