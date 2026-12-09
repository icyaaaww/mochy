package data

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// ReadPhysicalRange reads a contiguous physical sequence slice [fromSeq, toSeq]
// directly from branchID's log on a read snapshot, enforcing owner authorization
// and skipping structural genesis (seq 1).
func (s *Store) ReadPhysicalRange(ctx context.Context, owner kernel.OwnerID, branchID kernel.BranchID, fromSeq, toSeq kernel.Seq) (domain.PhysicalSlice, error) {
	var out domain.PhysicalSlice
	err := s.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var readErr error
		out, readErr = s.ReadPhysicalRangeIn(h, owner, branchID, fromSeq, toSeq)
		return readErr
	})
	return out, err
}

// ReadPhysicalRangeIn reads [fromSeq, toSeq] directly from branchID's log on
// snapshot or transaction h, enforcing owner authorization and skipping genesis
// (seq 1). Returns domain.ErrTreeNotFound for foreign owners and
// domain.ErrBranchDeleted for missing or deleted branches.
func (s *Store) ReadPhysicalRangeIn(h store.Snapshot, owner kernel.OwnerID, branchID kernel.BranchID, fromSeq, toSeq kernel.Seq) (domain.PhysicalSlice, error) {
	v, err := scanView(query.Of(h).QueryRow("SELECT "+branchCols+" FROM conv_branches WHERE id = ?", branchID).Scan)
	if errors.Is(err, store.ErrNotFound) {
		return domain.PhysicalSlice{}, domain.ErrBranchDeleted
	}
	if err != nil {
		return domain.PhysicalSlice{}, err
	}
	if err := v.Authorize(owner); err != nil {
		return domain.PhysicalSlice{}, err
	}
	if v.Deleted {
		return domain.PhysicalSlice{}, domain.ErrBranchDeleted
	}
	lo, hi, ok := domain.ClampPhysicalRange(fromSeq, toSeq, v.Head)
	slice := domain.PhysicalSlice{
		TreeID:   v.Tree,
		BranchID: branchID,
		Head:     v.Head,
		FromSeq:  lo,
		ToSeq:    hi,
	}
	if !ok {
		return slice, nil
	}
	for rec, err := range s.db.Logs().Range(h, logTable, string(branchID), lo-1, hi) {
		if err != nil {
			return domain.PhysicalSlice{}, err
		}
		e, err := wire.Upcast(wire.RawEntry{
			Type: wire.EntryType{Kind: rec.Type, Version: rec.Ver},
			Body: json.RawMessage(rec.Data),
		})
		if err != nil {
			return domain.PhysicalSlice{}, err
		}
		slice.Entries = append(slice.Entries, domain.PhysicalEntry{
			Ref:   wire.NodeRef{Branch: branchID, Seq: rec.Seq},
			Entry: e,
			At:    rec.At,
		})
	}
	return slice, nil
}

func (r branches) ReadPhysicalRange(_ context.Context, owner kernel.OwnerID, b kernel.BranchID, from, to kernel.Seq) (domain.PhysicalSlice, error) {
	return (&Store{db: r.db}).ReadPhysicalRangeIn(r.h, owner, b, from, to)
}
