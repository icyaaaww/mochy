package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The memory kinds. A consolidation and a reset are the owner's
// consolidation lane: at most one of them is live at a time.
const (
	KindGenerate    workdomain.KindName = "memory.generate"
	KindStage1      workdomain.KindName = "memory.stage1"
	KindConsolidate workdomain.KindName = "memory.consolidate"
	KindReset       workdomain.KindName = "memory.reset"
)

// Task is the payload of every memory kind; each kind sets its fields.
// Epoch is the owner's reset count when it was queued: one queued before
// a reset ends without writing.
type Task struct {
	Owner     kernel.OwnerID  `json:"owner"`
	Epoch     int64           `json:"epoch"`
	Branch    kernel.BranchID `json:"branch,omitempty"`
	Run       kernel.RunID    `json:"run,omitempty"`
	Generate  bool            `json:"generate,omitempty"`
	Wake      bool            `json:"wake,omitempty"`
	Thread    string          `json:"thread,omitempty"`
	Watermark int64           `json:"watermark,omitempty"`
	Model     string          `json:"model,omitempty"`
}

// ParseTask decodes a memory item's payload; a payload without an owner
// is invalid.
func ParseTask(b []byte) (Task, error) {
	var t Task
	if err := json.Unmarshal(b, &t); err != nil || t.Owner == "" {
		return Task{}, fmt.Errorf("memory: invalid task payload: %w", errors.Join(err, errors.New("no owner")))
	}
	return t, nil
}

// ownerKey is the key of the owner's lane items; stage-1 keys extend it,
// so prefix finds the owner's stage-1 items.
func ownerKey(o kernel.OwnerID) workdomain.DedupeKey { return workdomain.DedupeKey(o) }

// stage1Key carries the epoch, so a job of a reset epoch never holds the
// key of the same session's job after the reset.
func stage1Key(o kernel.OwnerID, epoch int64, thread string) workdomain.DedupeKey {
	return workdomain.DedupeKey(fmt.Sprintf("%s/%d/%s", o, epoch, thread))
}
func prefix(o kernel.OwnerID) string { return string(o) + "/" }

func encode(t Task) ([]byte, error) { return json.Marshal(t) }

func (s *Service) enqueue(ctx context.Context, tx store.Tx, kind workdomain.KindName, key workdomain.DedupeKey, t Task, due time.Time) error {
	payload, err := encode(t)
	if err != nil {
		return err
	}
	_, _, err = s.d.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: kind, Key: key, Payload: payload, Due: due})
	return err
}

// liveStage1 are the owner's live stage-1 items of epoch but self, by
// thread. One whose watermark is already recorded has committed and is
// only waiting for its end, so it is not counted.
func (s *Service) liveStage1(ctx context.Context, tx store.Tx, r StateRepo, t Task, self workdomain.ItemID) (map[string]bool, error) {
	items, err := s.d.Work.LiveTx(ctx, tx, KindStage1, prefix(t.Owner))
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, it := range items {
		in, err := ParseTask(it.Payload)
		if err != nil || it.ID == self || in.Epoch != t.Epoch {
			continue
		}
		done, ok, err := r.Watermark(t.Owner, in.Thread)
		if err != nil {
			return nil, err
		}
		if !ok || done < in.Watermark {
			live[in.Thread] = true
		}
	}
	return live, nil
}

// laneBusy reports a live consolidation or reset of the owner.
func (s *Service) laneBusy(ctx context.Context, tx store.Tx, o kernel.OwnerID, self workdomain.ItemID) (bool, error) {
	for _, kind := range []workdomain.KindName{KindConsolidate, KindReset} {
		items, err := s.d.Work.LiveTx(ctx, tx, kind, string(o))
		if err != nil {
			return false, err
		}
		for _, it := range items {
			if it.Key == ownerKey(o) && it.ID != self {
				return true, nil
			}
		}
	}
	return false, nil
}

// ensurePhase2 is the one way a consolidation is queued; tx holds the user
// lock. While a stage-1 item of the epoch is live it queues none: the last
// to end queues it. A live consolidation or reset takes the trigger: a
// queued one, including one waiting out the cooldown, consolidates
// everything committed before it runs, and a running one drops it, for a
// later trigger to queue again. Otherwise it queues one due once the
// owner's pacing has passed.
func (s *Service) ensurePhase2(ctx context.Context, tx store.Tx, r StateRepo, t Task, self workdomain.ItemID) error {
	live, err := s.liveStage1(ctx, tx, r, t, self)
	if err != nil || len(live) > 0 {
		return err
	}
	if busy, err := s.laneBusy(ctx, tx, t.Owner, self); err != nil || busy {
		return err
	}
	at, err := r.NotBefore(t.Owner)
	if err != nil {
		return err
	}
	due := s.d.Clock.Now()
	if at > due.Unix() {
		due = time.Unix(at, 0)
	}
	return s.enqueue(ctx, tx, KindConsolidate, ownerKey(t.Owner), Task{Owner: t.Owner, Epoch: t.Epoch, Model: t.Model}, due)
}

// current reports whether t was queued in the owner's current epoch.
func current(r StateRepo, t Task) (bool, error) {
	e, err := r.Epoch(t.Owner)
	return e == t.Epoch, err
}

// QueueIfSelected queues a consolidation when the source's output is part
// of the last one: its session took in external content. The trigger has
// no run, so the consolidation runs on the configured or default model.
func (s *Service) QueueIfSelected(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) error {
	return s.inTx(ctx, o, func(tx store.Tx, r StateRepo) error {
		th, ok, err := r.Thread(o, b)
		if err != nil || !ok {
			return err
		}
		if err := r.Pollute(o, b); err != nil {
			return err
		}
		selected, err := r.Selected(o, th.Source)
		if err != nil || !selected {
			return err
		}
		e, err := r.Epoch(o)
		if err != nil {
			return err
		}
		return s.ensurePhase2(ctx, tx, r, Task{Owner: o, Epoch: e}, "")
	})
}
