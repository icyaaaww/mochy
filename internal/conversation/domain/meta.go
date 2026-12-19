package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Title is a branch title and who set it.
type Title struct {
	Text   string
	Source wire.TitleSource
}

// BranchMeta is the small per-branch aggregate for title, pin and deletion,
// kept out of the log so it never contends with the writer's appends.
type BranchMeta struct {
	branch   kernel.BranchID
	kind     wire.BranchKind
	title    *Title
	pinned   bool
	pinnedAt time.Time
	deleted  bool
	version  int64
}

// MetaSnapshot is the stored form of a BranchMeta. Version is the CAS token.
type MetaSnapshot struct {
	Branch   kernel.BranchID
	Kind     wire.BranchKind
	Title    *Title
	Pinned   bool
	PinnedAt time.Time
	Deleted  bool
	Version  int64
}

// NewMeta creates the meta of a new branch. A user branch takes the title
// inherited from its parent; a delegate branch never has one copied.
func NewMeta(b kernel.BranchID, kind wire.BranchKind, inherited *Title) BranchMeta {
	m := BranchMeta{branch: b, kind: kind}
	if kind == wire.BranchUser && inherited != nil {
		t := *inherited
		m.title = &t
	}
	return m
}

func RestoreMeta(s MetaSnapshot) BranchMeta {
	m := BranchMeta{branch: s.Branch, kind: s.Kind, pinned: s.Pinned, pinnedAt: s.PinnedAt,
		deleted: s.Deleted, version: s.Version}
	if s.Title != nil {
		t := *s.Title
		m.title = &t
	}
	return m
}

func (m BranchMeta) Snapshot() MetaSnapshot {
	s := MetaSnapshot{Branch: m.branch, Kind: m.kind, Pinned: m.pinned, PinnedAt: m.pinnedAt,
		Deleted: m.deleted, Version: m.version}
	if m.title != nil {
		t := *m.title
		s.Title = &t
	}
	return s
}

func (m BranchMeta) Branch() kernel.BranchID { return m.branch }
func (m BranchMeta) Kind() wire.BranchKind   { return m.kind }
func (m BranchMeta) Pinned() bool            { return m.pinned }
func (m BranchMeta) Deleted() bool           { return m.deleted }
func (m BranchMeta) Version() int64          { return m.version }

// Title returns a copy of the title, nil when none is set.
func (m BranchMeta) Title() *Title {
	if m.title == nil {
		return nil
	}
	t := *m.title
	return &t
}

// SetTitle sets t. A lower-precedence source never replaces a higher one
// (auto < tool < user): that write is ignored without an event. No event is
// returned when nothing changes.
func (m *BranchMeta) SetTitle(t Title) (*wire.TitleSet, error) {
	if m.deleted {
		return nil, ErrBranchDeleted
	}
	if m.title != nil && wire.TitleSourceRank(t.Source) < wire.TitleSourceRank(m.title.Source) {
		return nil, nil
	}
	if m.title != nil && *m.title == t {
		return nil, nil
	}
	m.title = &t
	return &wire.TitleSet{Branch: m.branch, Text: t.Text, Source: t.Source}, nil
}

// SetPinned changes the pin; no event when the state is unchanged.
func (m *BranchMeta) SetPinned(on bool, at time.Time) (*wire.PinSet, error) {
	if m.deleted {
		return nil, ErrBranchDeleted
	}
	if m.pinned == on {
		return nil, nil
	}
	m.pinned = on
	m.pinnedAt = at
	return &wire.PinSet{Branch: m.branch, Pinned: on, At: at}, nil
}

// Delete marks the branch deleted, a terminal state.
func (m *BranchMeta) Delete(at time.Time) error {
	if m.deleted {
		return ErrBranchDeleted
	}
	m.deleted = true
	return nil
}
