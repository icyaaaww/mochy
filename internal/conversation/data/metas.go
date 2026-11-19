package data

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// metas implements app.MetaRepo. A title is stored as text and source,
// both empty when none is set.
type metas struct{ *repos }

// Get of a missing meta is ErrBranchDeleted: only a purge removes one.
func (r metas) Get(_ context.Context, b kernel.BranchID) (domain.BranchMeta, error) {
	var s domain.MetaSnapshot
	var title, source string
	var pinnedAt *time.Time
	err := r.q.QueryRow("SELECT branch, kind, title, title_source, pinned, pinned_at, deleted, version "+
		"FROM conv_metas WHERE branch = ?", b).
		Scan(&s.Branch, &s.Kind, &title, &source, &s.Pinned, &pinnedAt, &s.Deleted, &s.Version)
	if errors.Is(err, store.ErrNotFound) {
		return domain.BranchMeta{}, domain.ErrBranchDeleted
	}
	if err != nil {
		return domain.BranchMeta{}, err
	}
	if source != "" {
		s.Title = &domain.Title{Text: title, Source: wire.TitleSource(source)}
	}
	s.PinnedAt = deref(pinnedAt)
	return domain.RestoreMeta(s), nil
}

// Insert keeps an existing meta, so a replayed genesis leaves it as is.
func (r metas) Insert(_ context.Context, m domain.BranchMeta) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	s := m.Snapshot()
	title, source := titleCols(s.Title)
	_, err = query.Of(tx).Exec("INSERT INTO conv_metas (branch, kind, title, title_source, pinned, pinned_at, deleted, version) "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
		s.Branch, s.Kind, title, source, s.Pinned, timeOrNil(s.PinnedAt), s.Deleted, s.Version)
	return err
}

// Save CASes on the version read and moves it on by one.
func (r metas) Save(_ context.Context, m domain.BranchMeta) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	s := m.Snapshot()
	title, source := titleCols(s.Title)
	res, err := query.Of(tx).Exec("UPDATE conv_metas SET title = ?, title_source = ?, pinned = ?, pinned_at = ?, "+
		"deleted = ?, version = version + 1 WHERE branch = ? AND version = ?",
		title, source, s.Pinned, timeOrNil(s.PinnedAt), s.Deleted, s.Branch, s.Version)
	if err != nil {
		return err
	}
	err = query.ExpectOne(res)
	if errors.Is(err, store.ErrVersionConflict) {
		return domain.ErrMetaVersionConflict
	}
	return err
}

func titleCols(t *domain.Title) (string, string) {
	if t == nil {
		return "", ""
	}
	return t.Text, string(t.Source)
}

// AutoTitle writes t only where no title is set, so it never conflicts
// with a concurrent Save; Save's version check is what it moves.
func (r metas) AutoTitle(_ context.Context, b kernel.BranchID, t domain.Title) (bool, error) {
	tx, err := r.writeTx()
	if err != nil {
		return false, err
	}
	res, err := query.Of(tx).Exec("UPDATE conv_metas SET title = ?, title_source = ?, version = version + 1 "+
		"WHERE branch = ? AND title_source = '' AND deleted = ?", t.Text, string(t.Source), b, false)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
