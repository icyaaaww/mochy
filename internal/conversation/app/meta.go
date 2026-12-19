package app

import (
	"context"
	"errors"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// ErrNotUserBranch is returned when a user-session-only title update targets a
// delegated sub-agent branch.
var ErrNotUserBranch = errors.New("conversation: branch is not a user session")

// SetTitleResult reports the effective title after an atomic SetTitle attempt.
type SetTitleResult struct {
	Title   string
	Updated bool
	Blocked bool
}

// SetTitle sets a branch title; a lost meta CAS rereads and reruns.
type SetTitle struct{ deps Deps }

func NewSetTitle(d Deps) SetTitle { return SetTitle{deps: d} }

func (u SetTitle) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, t domain.Title) error {
	_, err := u.Apply(ctx, owner, b, t)
	return err
}

// Apply atomically updates b's title (or its independent forked line's title)
// enforcing source precedence (auto < tool < user) and returns the effective
// committed title and whether the write took effect or was blocked by a higher
// precedence source.
func (u SetTitle) Apply(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, t domain.Title) (SetTitleResult, error) {
	var out SetTitleResult
	err := retryListing(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos, l *actapp.Listing) error {
		m, err := loadMeta(ctx, r, l, owner, b)
		if err != nil {
			return err
		}
		if t.Source == wire.TitleTool && m.Kind() != wire.BranchUser {
			return ErrNotUserBranch
		}
		before, hasLine, err := l.InspectLine(ctx, owner, b)
		if err != nil {
			return err
		}
		var res SetTitleResult
		if hasLine && before.IsForkedLine {
			ev, err := m.SetTitle(t)
			if err != nil {
				return err
			}
			if ev != nil {
				if err := r.Metas().Save(ctx, m); err != nil {
					return err
				}
			}
			if wire.TitleSourceRank(t.Source) >= wire.TitleSourceRank(before.Source) &&
				(t.Text != before.CurrentTitle || t.Source != before.Source) {
				if err := r.Facts().Publish(ctx, wire.TitleSet{Branch: b, Text: t.Text, Source: t.Source}); err != nil {
					return err
				}
			}
			// Flush now (after Metas().Save, keeping activity_trees as the last
			// lock in the Tx) so re-reading under the tree lock reflects any
			// concurrent update serialized on PostgreSQL.
			if err := l.Flush(ctx); err != nil {
				return err
			}
			after, _, err := l.InspectLine(ctx, owner, b)
			if err != nil {
				return err
			}
			blocked := wire.TitleSourceRank(t.Source) < wire.TitleSourceRank(after.Source)
			updated := !blocked && after.CurrentTitle == t.Text &&
				(before.CurrentTitle != after.CurrentTitle || before.Source != after.Source)
			res = SetTitleResult{Title: after.CurrentTitle, Updated: updated, Blocked: blocked}
		} else {
			prev := m.Title()
			ev, err := m.SetTitle(t)
			if err != nil {
				return err
			}
			if ev == nil {
				cur := m.Title()
				res = SetTitleResult{
					Title:   cur.Text,
					Updated: false,
					Blocked: wire.TitleSourceRank(t.Source) < wire.TitleSourceRank(cur.Source),
				}
			} else {
				if err := saveMeta(ctx, r, m, *ev); err != nil {
					return err
				}
				res = SetTitleResult{
					Title:   t.Text,
					Updated: prev == nil || prev.Text != t.Text,
				}
			}
		}
		if l != nil && l.Tx() != nil {
			l.Tx().OnCommit(func() { out = res })
		} else {
			out = res
		}
		return nil
	})
	return out, err
}

// SetPinned pins or unpins a branch; a lost meta CAS rereads and reruns.
type SetPinned struct{ deps Deps }

func NewSetPinned(d Deps) SetPinned { return SetPinned{deps: d} }

func (u SetPinned) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, on bool) error {
	at := u.deps.Clock.Now()
	return retryListing(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos, l *actapp.Listing) error {
		m, err := loadMeta(ctx, r, l, owner, b)
		if err != nil {
			return err
		}
		ev, err := m.SetPinned(on, at)
		if err != nil || ev == nil {
			return err
		}
		return saveMeta(ctx, r, m, *ev)
	})
}

func loadMeta(ctx context.Context, r Repos, l *actapp.Listing, owner kernel.OwnerID, b kernel.BranchID) (domain.BranchMeta, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	m, err := writable(ctx, r, v, owner)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	// Checked after writable (which checks owner and Deleted first) so deleted
	// visible branches still report ErrBranchDeleted while hidden branches
	// report ErrBranchNotFound.
	visible, err := l.BranchVisible(ctx, owner, b)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	if !visible {
		return domain.BranchMeta{}, domain.ErrBranchNotFound
	}
	return m, nil
}

func saveMeta(ctx context.Context, r Repos, m domain.BranchMeta, f wire.Fact) error {
	if err := r.Metas().Save(ctx, m); err != nil {
		return err
	}
	return r.Facts().Publish(ctx, f)
}
