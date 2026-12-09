package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// inheritBranchEpisode copies forkBranch's episode summary onto child when the
// fork branch's episode covers only entries at or before forkSeq. Called inside
// the fork admission Tx right after inserting the child's conv_branches row.
func inheritBranchEpisode(tx store.Tx, child, forkBranch kernel.BranchID, forkSeq kernel.Seq) error {
	parent, found, err := getEpisodeOn(query.Of(tx), forkBranch)
	if err != nil || !found {
		return err
	}
	if !domain.CanInheritEpisode(parent, forkSeq) {
		return nil
	}
	inh := domain.InheritedEpisode(child, parent)
	_, err = query.Of(tx).Exec(
		`INSERT INTO branch_episodes (branch_id, covered_up_to_seq, summary_text, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (branch_id) DO NOTHING`,
		inh.BranchID, inh.CoveredUpToSeq, inh.SummaryText, inh.UpdatedAt,
	)
	return err
}

func getEpisodeOn(q query.Q, branchID kernel.BranchID) (domain.BranchEpisode, bool, error) {
	ep := domain.BranchEpisode{BranchID: branchID}
	err := q.QueryRow(
		`SELECT covered_up_to_seq, summary_text, updated_at FROM branch_episodes WHERE branch_id = ?`,
		branchID,
	).Scan(&ep.CoveredUpToSeq, &ep.SummaryText, &ep.UpdatedAt)
	if errors.Is(err, store.ErrNotFound) {
		return domain.BranchEpisode{}, false, nil
	}
	if err != nil {
		return domain.BranchEpisode{}, false, err
	}
	return ep, true, nil
}

// GetEpisode reads branchID's episode summary on a read snapshot.
func (s *Store) GetEpisode(ctx context.Context, branchID kernel.BranchID) (domain.BranchEpisode, bool, error) {
	var (
		ep    domain.BranchEpisode
		found bool
	)
	err := s.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var readErr error
		ep, found, readErr = s.GetEpisodeTx(h, branchID)
		return readErr
	})
	return ep, found, err
}

// GetEpisodeTx reads branchID's episode summary on snapshot or transaction h.
func (s *Store) GetEpisodeTx(h store.Snapshot, branchID kernel.BranchID) (domain.BranchEpisode, bool, error) {
	return getEpisodeOn(query.Of(h), branchID)
}

// UpsertEpisodeTx atomically writes ep inside tx after verifying under a branch
// row lock that the branch still exists and is not deleted. covered_up_to_seq
// advances monotonically so stale commits never roll back progress.
func (s *Store) UpsertEpisodeTx(tx store.Tx, ep domain.BranchEpisode) error {
	if ep.BranchID == "" {
		return fmt.Errorf("conversation: upsert episode: empty branch id")
	}
	q := query.Of(tx)
	var deleted bool
	err := q.QueryRow(
		`SELECT deleted FROM conv_branches WHERE id = ?`+query.Pick(s.db.Engine(), " FOR UPDATE", ""),
		ep.BranchID,
	).Scan(&deleted)
	if errors.Is(err, store.ErrNotFound) || (err == nil && deleted) {
		return domain.ErrBranchDeleted
	}
	if err != nil {
		return err
	}
	_, err = q.Exec(`INSERT INTO branch_episodes (branch_id, covered_up_to_seq, summary_text, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (branch_id) DO UPDATE SET
	covered_up_to_seq = excluded.covered_up_to_seq,
	summary_text = excluded.summary_text,
	updated_at = excluded.updated_at
WHERE excluded.covered_up_to_seq >= branch_episodes.covered_up_to_seq`,
		ep.BranchID, ep.CoveredUpToSeq, ep.SummaryText, ep.UpdatedAt,
	)
	return err
}

// DeleteEpisodeTx removes branchID's episode row inside tx.
func (s *Store) DeleteEpisodeTx(tx store.Tx, branchID kernel.BranchID) error {
	_, err := query.Of(tx).Exec(`DELETE FROM branch_episodes WHERE branch_id = ?`, branchID)
	return err
}

func (r branches) GetEpisode(_ context.Context, b kernel.BranchID) (domain.BranchEpisode, bool, error) {
	return (&Store{db: r.db}).GetEpisodeTx(r.h, b)
}

func (r branches) UpsertEpisode(_ context.Context, ep domain.BranchEpisode) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	return (&Store{db: r.db}).UpsertEpisodeTx(tx, ep)
}
