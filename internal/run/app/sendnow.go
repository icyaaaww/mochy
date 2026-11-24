package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// SendNow posts a message that takes over the conversation: foreground
// delegations move to the background and the questions the run waits for
// are superseded, which wakes it. On an idle branch it is Send.
type SendNow struct{ admission *Admission }

// NewSendNow commits on a's stores.
func NewSendNow(a *Admission) *SendNow { return &SendNow{admission: a} }

func (u *SendNow) Do(ctx context.Context, p kernel.Principal, in SendInput) (AdmitOutput, error) {
	out, err := u.once(ctx, p, in)
	if errors.Is(err, store.ErrVersionConflict) {
		out, err = u.once(ctx, p, in)
	}
	return out, err
}

func (u *SendNow) once(ctx context.Context, p kernel.Principal, in SendInput) (AdmitOutput, error) {
	active, err := u.active(ctx, p, in.Branch)
	if err != nil {
		return AdmitOutput{}, err
	}
	if active == nil {
		return u.admission.Send(ctx, p, in)
	}
	// The message joins the active run, so its model is the one to check.
	if hasImage, err := u.admission.checkImages(ctx, p.Owner, in.Message); err != nil {
		return AdmitOutput{}, err
	} else if hasImage {
		if err := u.admission.checkModel(ctx, p.Owner, active.Config); err != nil {
			return AdmitOutput{}, err
		}
	}
	hash, sentHash, err := requestHashes(sendAdmission(p, in))
	if err != nil {
		return AdmitOutput{}, err
	}
	rp := ReleasePlan{Run: *active, Branch: in.Branch, Message: in.Message, Key: in.Key, RequestHash: hash, SentHash: sentHash}
	if err := u.admission.stores.release(ctx, rp); err != nil {
		return AdmitOutput{}, err
	}
	return AdmitOutput{Run: active.ID, Exec: active.Exec(), Tree: active.Tree, Branch: in.Branch, Queued: true}, nil
}

// TakeOver is send-now for a turn already queued on b and set to deliver
// now: the active run's foreground delegations move to the background and
// its questions are superseded, so the turn reaches the model at the next
// boundary. An idle branch has nothing to take over; its
// wake delivers the turn.
func (u *SendNow) TakeOver(ctx context.Context, p kernel.Principal, b kernel.BranchID) error {
	err := u.takeOver(ctx, p, b)
	if errors.Is(err, store.ErrVersionConflict) {
		err = u.takeOver(ctx, p, b)
	}
	return err
}

func (u *SendNow) takeOver(ctx context.Context, p kernel.Principal, b kernel.BranchID) error {
	active, err := u.active(ctx, p, b)
	if err != nil || active == nil {
		return err
	}
	return u.admission.stores.release(ctx, ReleasePlan{Run: *active, Branch: b})
}

// active is the run writing b, nil when b is idle. An active run of
// another owner writes another owner's branch (domain.CheckOwner), refused
// before anything of the run is read.
func (u *SendNow) active(ctx context.Context, p kernel.Principal, b kernel.BranchID) (*domain.Record, error) {
	r, err := u.admission.runs.Active(ctx, b)
	if err != nil || r == nil {
		return nil, err
	}
	if err := domain.CheckOwner(p.Owner, r.Owner); err != nil {
		return nil, fmt.Errorf("%w: branch %s", err, b)
	}
	return r, nil
}
