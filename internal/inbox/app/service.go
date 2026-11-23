package app

import (
	"context"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Snapshot is the reads of one snapshot with no owner filter, which inbox
// /data implements: their callers hold the branch fence. Pending and
// PendingAt are the branch's Pending Items in Seq order, Claimed the items
// run claimed in Seq order, ClaimedMax the highest Seq run claimed (0 when
// none), and CallQuestions the questions run asked from toolCalls, calls
// that asked nothing omitted.
type Snapshot interface {
	SessionNotices(store.Snapshot, kernel.OwnerID, []kernel.BranchID, []kernel.RunID) ([]NoticeState, error)
	Pending(ctx context.Context, b kernel.BranchID) ([]domain.Item, error)
	PendingAt(sn store.Snapshot, b kernel.BranchID) ([]domain.Item, error)
	Claimed(ctx context.Context, run kernel.RunID) ([]domain.Item, error)
	ClaimedMax(ctx context.Context, run kernel.RunID) (domain.Seq, error)
	CallQuestions(ctx context.Context, run kernel.RunID, toolCalls []string) ([]domain.Question, error)
}

// Service is inbox for the contexts above it: Bind joins a Tx the caller
// opened, and the reads below run outside a Tx on one snapshot each.
type Service struct {
	bind Binder
	snap Snapshot
}

func NewService(bind Binder, snap Snapshot) *Service { return &Service{bind: bind, snap: snap} }

// Bind returns inbox's Repos in tx, publishing to facts.
func (s *Service) Bind(tx store.Tx, facts FactSink) Repos { return s.bind(tx, facts) }

// Claimable returns the pending items a claim at would take, in Seq order.
func (s *Service) Claimable(ctx context.Context, b kernel.BranchID, at domain.Boundary) ([]domain.Item, error) {
	items, err := s.snap.Pending(ctx, b)
	if err != nil {
		return nil, err
	}
	return selectClaimable(items, at), nil
}

// ClaimableAt returns the pending items a claim at would take, in Seq order,
// reusing the caller's shared snapshot.
func (s *Service) ClaimableAt(sn store.Snapshot, b kernel.BranchID, at domain.Boundary) ([]domain.Item, error) {
	items, err := s.snap.PendingAt(sn, b)
	if err != nil {
		return nil, err
	}
	return selectClaimable(items, at), nil
}

func selectClaimable(items []domain.Item, at domain.Boundary) []domain.Item {
	var out []domain.Item
	for _, i := range domain.SelectClaimable(items, at) {
		out = append(out, items[i])
	}
	return out
}

// PendingWake is what a wake of b needs: the Seq of its newest pending item
// (0 when none is pending) and the config of its earliest pending Turn
// that carries one (nil when none does).
func (s *Service) PendingWake(ctx context.Context, b kernel.BranchID) (domain.Seq, []byte, error) {
	items, err := s.snap.Pending(ctx, b)
	if err != nil {
		return 0, nil, err
	}
	var newest domain.Seq
	var config []byte
	for _, it := range items {
		newest = max(newest, it.Seq())
		if config == nil && it.Kind() == domain.Turn && len(it.Config()) > 0 {
			config = it.Config()
		}
	}
	return newest, config, nil
}

// Claimed returns the items run claimed, in Seq order.
func (s *Service) Claimed(ctx context.Context, run kernel.RunID) ([]domain.Item, error) {
	return s.snap.Claimed(ctx, run)
}

// ClaimedMax is the highest Seq run claimed, 0 when it claimed nothing.
func (s *Service) ClaimedMax(ctx context.Context, run kernel.RunID) (domain.Seq, error) {
	return s.snap.ClaimedMax(ctx, run)
}

// CallQuestions returns the questions run asked from toolCalls; calls that
// asked nothing are omitted.
func (s *Service) CallQuestions(ctx context.Context, run kernel.RunID, toolCalls []string) ([]domain.Question, error) {
	return s.snap.CallQuestions(ctx, run, toolCalls)
}

// NoticeStatesAt reads pending notices or the requested runs' claimed sequences in a shared snapshot.
func (s *Service) NoticeStatesAt(sn store.Snapshot, owner kernel.OwnerID, branches []kernel.BranchID, runs []kernel.RunID) ([]NoticeState, error) {
	return s.snap.SessionNotices(sn, owner, branches, runs)
}
