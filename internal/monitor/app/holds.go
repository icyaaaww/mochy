package app

import (
	"context"
	"errors"

	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
)

func monitorHoldKey(id domain.ID) string {
	return "monitor:" + string(id)
}

func monitorHoldFor(m domain.Monitor) (envdomain.Hold, bool) {
	if !m.HasCommand() || m.Machine != "" {
		return envdomain.Hold{}, false
	}
	kind := envdomain.HoldMonitorClock
	preventsSleep := false
	if m.Source() == domain.SourceStream {
		kind = envdomain.HoldMonitorStream
		preventsSleep = true
	}
	return envdomain.Hold{
		WorldID:       m.WorldID,
		HoldKey:       monitorHoldKey(m.ID),
		Kind:          kind,
		PreventsSleep: preventsSleep,
		Holder:        "",
		AttemptID:     string(m.ID),
	}, true
}

func (s *Service) resolveMonitorWorldIDIn(tx store.Tx, m domain.Monitor) (string, error) {
	if m.WorldID != "" {
		return m.WorldID, nil
	}
	if s.d.WorldHolds == nil || m.WorldKey == "" {
		return "", nil
	}
	w, err := s.d.WorldHolds(tx).ResolveWorldByKeyIn(string(m.WorldKey))
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return w.ID, nil
}

// acquireHoldIn acquires the durable monitor_stream or monitor_clock hold for a
// command-bearing sandbox monitor inside tx. Pure reminders and machine-targeted
// monitors take no sandbox hold.
func (s *Service) acquireHoldIn(tx store.Tx, m domain.Monitor) error {
	if s.d.WorldHolds == nil {
		return nil
	}
	h, ok := monitorHoldFor(m)
	if !ok {
		return nil
	}
	worldID, err := s.resolveMonitorWorldIDIn(tx, m)
	if err != nil || worldID == "" {
		return err
	}
	h.WorldID = worldID
	_, err = s.d.WorldHolds(tx).AcquireHoldIn(worldID, h)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, envdomain.ErrWorldReclaimed) {
		return nil
	}
	return err
}

// releaseHoldIn releases m's durable sandbox world hold inside tx. It is
// idempotent and ignores missing or already-reclaimed worlds.
func (s *Service) releaseHoldIn(tx store.Tx, m domain.Monitor) error {
	if s.d.WorldHolds == nil || !m.HasCommand() || m.Machine != "" {
		return nil
	}
	worldID, err := s.resolveMonitorWorldIDIn(tx, m)
	if err != nil || worldID == "" {
		return err
	}
	_, err = s.d.WorldHolds(tx).ReleaseHoldIn(worldID, monitorHoldKey(m.ID), string(m.ID))
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, envdomain.ErrWorldReclaimed) {
		return nil
	}
	return err
}

// releaseHold releases m's sandbox world hold in its own short transaction
// using context.WithoutCancel(ctx) after stream process stop completes so the
// 24h output retention window stays sleepable.
func (s *Service) releaseHold(ctx context.Context, m domain.Monitor) {
	if s.d.WorldHolds == nil || !m.HasCommand() || m.Machine != "" {
		return
	}
	rctx := context.WithoutCancel(ctx)
	if err := s.d.DB.InTx(rctx, func(_ context.Context, tx store.Tx) error {
		return s.releaseHoldIn(tx, m)
	}); err != nil {
		s.d.Log.WarnContext(rctx, "monitor: release sandbox world hold", "monitor", m.ID, "err", err)
	}
}

// BackfillWorldIDs pins active legacy command-bearing sandbox monitors whose
// world_id is still empty by resolving their world_key through environment/app
// and acquiring their durable monitor_stream / monitor_clock holds before
// env.sweep runs.
func (s *Service) BackfillWorldIDs(ctx context.Context) error {
	if s.d.ListUnpinned == nil || s.d.BackfillRow == nil || s.d.WorldHolds == nil {
		return nil
	}
	var unpinned []domain.Monitor
	if err := s.d.DB.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		unpinned, err = s.d.ListUnpinned(h)
		return err
	}); err != nil {
		return err
	}
	for _, m := range unpinned {
		if err := s.d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			worldID, err := s.resolveMonitorWorldIDIn(tx, m)
			if err != nil || worldID == "" {
				return err
			}
			updated, err := s.d.BackfillRow(tx, m.ID, worldID, m.World.Handle)
			if err != nil || !updated {
				return err
			}
			pinned := m
			pinned.WorldID = worldID
			if pinned.ContainerHandle == "" {
				pinned.ContainerHandle = pinned.World.Handle
			}
			return s.acquireHoldIn(tx, pinned)
		}); err != nil {
			return err
		}
	}
	return nil
}
