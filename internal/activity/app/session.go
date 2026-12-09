package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// SessionPage selects actual branches, including the ones folded into a sidebar line.
type SessionPage struct {
	Owner            kernel.OwnerID
	Branch           kernel.BranchID
	Tree             kernel.TreeID
	Pins, Recent     bool
	OnlyLive         bool
	Live             []kernel.BranchID
	Before           time.Time
	AfterID          kernel.BranchID
	Limit            int
	ExcludeDelegated bool
}

// SessionEntry is the activity summary of one addressable branch.
type SessionEntry struct {
	Branch, Parent  kernel.BranchID
	Tree            kernel.TreeID
	Title, Preview  string
	LastActivityAt  time.Time
	LatestRun       kernel.RunID
	Pending         int
	Waiting, Pinned bool
}

// GetSessions reads a session's activity from the same snapshot as its run state.
type GetSessions struct {
	page func(store.Snapshot, SessionPage) ([]SessionEntry, error)
}

func NewGetSessions(read func(store.Snapshot, SessionPage) ([]SessionEntry, error)) GetSessions {
	return GetSessions{page: read}
}

func (u GetSessions) Branch(sn store.Snapshot, owner kernel.OwnerID, b kernel.BranchID) (*SessionEntry, error) {
	rows, err := u.page(sn, SessionPage{Owner: owner, Branch: b})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (u GetSessions) History(sn store.Snapshot, owner kernel.OwnerID, before time.Time, id kernel.BranchID, limit int) ([]SessionEntry, error) {
	return u.page(sn, SessionPage{Owner: owner, Before: before, AfterID: id, Limit: limit})
}

// NonDelegatedHistory pages visible branches excluding sub-agent delegated
// branches before applying Limit.
func (u GetSessions) NonDelegatedHistory(sn store.Snapshot, owner kernel.OwnerID, before time.Time, id kernel.BranchID, limit int) ([]SessionEntry, error) {
	return u.page(sn, SessionPage{Owner: owner, Before: before, AfterID: id, Limit: limit, ExcludeDelegated: true})
}

// Recent returns all pinned branches and a page of unpinned ones. Only the latter consume the limit.
func (u GetSessions) Recent(sn store.Snapshot, owner kernel.OwnerID, live []kernel.BranchID, limit int) (pinned, rows []SessionEntry, err error) {
	pinned, err = u.page(sn, SessionPage{Owner: owner, Pins: true})
	if err != nil {
		return nil, nil, err
	}
	page := SessionPage{Owner: owner, Recent: true, Live: live, Limit: limit}
	if len(live) > 0 {
		page.OnlyLive = true
		rows, err = u.page(sn, page)
		if err != nil {
			return nil, nil, err
		}
		page.Limit -= len(rows)
		page.OnlyLive = false
	}
	if page.Limit > 0 {
		more, err := u.page(sn, page)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, more...)
	}
	return pinned, rows, nil
}

// BranchAccess checks whether a branch exists and belongs to an owner on its
// own read snapshot, so HTTP entries do not hold store.DB directly.
type BranchAccess struct {
	db       store.DB
	sessions GetSessions
}

// NewBranchAccess builds a BranchAccess backed by db and sessions.
func NewBranchAccess(db store.DB, sessions GetSessions) *BranchAccess {
	return &BranchAccess{db: db, sessions: sessions}
}

// Exists reports whether branch b exists and belongs to owner.
func (a *BranchAccess) Exists(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) (bool, error) {
	var found bool
	err := a.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		found = false
		e, err := a.sessions.Branch(sn, owner, b)
		found = e != nil
		return err
	})
	return found, err
}

// TreeExists reports whether tree t has at least one visible session entry
// owned by owner.
func (a *BranchAccess) TreeExists(ctx context.Context, owner kernel.OwnerID, t kernel.TreeID) (bool, error) {
	var found bool
	err := a.db.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		found = false
		rows, err := a.sessions.page(sn, SessionPage{Owner: owner, Tree: t, Limit: 1})
		found = len(rows) > 0
		return err
	})
	return found, err
}
