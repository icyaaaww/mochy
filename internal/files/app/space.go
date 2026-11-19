package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/files/domain"
)

// The cloud space as the user's pages and the agent's cloud tools use it,
// beside the entry use cases in entry.go and read.go.

// BrowseSpace is one directory of the space, or with a query the files
// below it whose name holds the query, ordered by domain.Browse.
type BrowseSpace struct {
	tx   txRepos
	cfg  Config
	list *ListSpace
}

func NewBrowseSpace(t Transactor, bind Binder, cfg Config) *BrowseSpace {
	return &BrowseSpace{tx: txRepos{t, bind}, cfg: cfg, list: NewListSpace(t, bind, cfg)}
}

func (u *BrowseSpace) Do(ctx context.Context, a domain.Actor, dir domain.Path, q string) (domain.Browsed, error) {
	if err := u.cfg.grants.CanRead(a, a.Owner, dir); err != nil {
		return domain.Browsed{}, err
	}
	if q != "" {
		var hits []domain.EntryView
		err := u.list.Walk(ctx, a, dir, func(e domain.EntryView) error {
			if e.Path != dir && domain.NameMatches(e.Path, q) {
				hits = append(hits, e)
			}
			return nil
		})
		return domain.Browse(nil, hits), err
	}
	var es []domain.EntryView
	var dirs []domain.Path
	err := u.tx.do(ctx, func(s Store) (err error) {
		es, dirs, err = s.Level(a.Owner, dir)
		return err
	})
	if err != nil {
		return domain.Browsed{}, err
	}
	var b domain.Browsed
	for _, d := range dirs {
		if u.cfg.grants.CanRead(a, a.Owner, d) == nil {
			b.Dirs = append(b.Dirs, d)
		}
	}
	for _, e := range es {
		if u.cfg.grants.CanRead(a, a.Owner, e.Path) == nil {
			b.Entries = append(b.Entries, e)
		}
	}
	return domain.Browse(b.Dirs, b.Entries), nil
}

// Walk calls fn for every readable entry at p or below it, in path order,
// a page at a time; fn's error stops the walk and is returned.
func (u *ListSpace) Walk(ctx context.Context, a domain.Actor, p domain.Path, fn func(domain.EntryView) error) error {
	for cursor := ""; ; {
		l, err := u.Do(ctx, a, p, cursor, MaxListLimit)
		if err != nil {
			return err
		}
		for _, e := range l.Entries {
			if err := fn(e); err != nil {
				return err
			}
		}
		if cursor = l.Next; cursor == "" {
			return nil
		}
	}
}

// StatEntry reads an entry's view.
type StatEntry struct {
	tx  txRepos
	cfg Config
}

func NewStatEntry(t Transactor, bind Binder, cfg Config) *StatEntry {
	return &StatEntry{tx: txRepos{t, bind}, cfg: cfg}
}

func (u *StatEntry) Do(ctx context.Context, a domain.Actor, p domain.Path) (domain.EntryView, error) {
	e, err := readableEntry(ctx, u.tx, u.cfg, a, p)
	return e.View(), err
}

// MakeFolder records a folder the user made, which the space lists while
// it holds nothing.
type MakeFolder struct {
	tx  txRepos
	cfg Config
}

func NewMakeFolder(t Transactor, bind Binder, cfg Config) *MakeFolder {
	return &MakeFolder{tx: txRepos{t, bind}, cfg: cfg}
}

func (u *MakeFolder) Do(ctx context.Context, a domain.Actor, p domain.Path) error {
	if p.IsRoot() {
		return domain.ErrInvalidPath
	}
	if err := u.cfg.grants.CanWrite(a, a.Owner, p); err != nil {
		return err
	}
	return u.tx.do(ctx, func(s Store) error { return s.PutFolder(a.Owner, p) })
}

// deleteBatch is how many entries one transaction of DeleteTree removes.
const deleteBatch = 200

// DeleteTree removes every entry below dir and the folders made there, a
// batch per transaction; the released objects are reclaimed by work as
// any replaced object is. An entry at dir itself is a file beside the
// folder and stays. A failure leaves the batches before it removed.
type DeleteTree struct {
	tx    txRepos
	clock Clock
	cfg   Config
}

func NewDeleteTree(t Transactor, bind Binder, c Clock, cfg Config) *DeleteTree {
	return &DeleteTree{tx: txRepos{t, bind}, clock: c, cfg: cfg}
}

func (u *DeleteTree) Do(ctx context.Context, a domain.Actor, dir domain.Path) error {
	if dir.IsRoot() {
		return domain.ErrInvalidPath
	}
	if err := u.cfg.grants.CanWrite(a, a.Owner, dir); err != nil {
		return err
	}
	for cursor := ""; ; {
		var next string
		err := u.tx.do(ctx, func(s Store) error {
			es, _, n, err := s.ListEntries(a.Owner, dir, cursor, deleteBatch)
			if err != nil {
				return err
			}
			next = n
			return u.remove(s, a, dir, es)
		})
		if err != nil {
			return err
		}
		if cursor = next; cursor == "" {
			break
		}
	}
	return u.tx.do(ctx, func(s Store) error { return s.DropFolders(a.Owner, dir) })
}

func (u *DeleteTree) remove(s Store, a domain.Actor, dir domain.Path, es []domain.EntryView) error {
	var ch Changes
	now := u.clock.Now()
	for _, v := range es {
		if v.Path == dir {
			continue
		}
		cur, err := readSlot(s, a.Owner, v.Path)
		if err != nil {
			return err
		}
		if cur.entry == nil {
			continue // removed by another writer since the page was read
		}
		pl, err := domain.RemoveEntry(a, *cur.entry, *cur.obj, cur.entry.Token(), u.cfg.grants)
		if err != nil {
			return err
		}
		one := u.cfg.placementChanges(pl, map[domain.ObjectID]Version{cur.obj.ID(): cur.version}, now)
		ch.Objects = append(ch.Objects, one.Objects...)
		ch.Entries = append(ch.Entries, one.Entries...)
		ch.Reclaim = append(ch.Reclaim, one.Reclaim...)
	}
	if len(ch.Entries) == 0 {
		return nil
	}
	return s.Apply(ch)
}

// overwriteTries bounds how often PutEntry rereads a path a concurrent
// writer moved.
const overwriteTries = 3

// PutEntry writes bytes to a path whatever it holds, as the old cloud
// space overwrote a key: it writes at the token it reads and, when a
// concurrent write moved the path, reads it again.
type PutEntry struct {
	write *WriteEntry
	stat  *StatEntry
}

func NewPutEntry(t Transactor, bind Binder, b Blobs, c Clock, cfg Config) *PutEntry {
	return &PutEntry{write: NewWriteEntry(t, bind, b, c, cfg), stat: NewStatEntry(t, bind, cfg)}
}

func (u *PutEntry) Do(ctx context.Context, r WriteRequest) (domain.EntryView, error) {
	for try := 1; ; try++ {
		cur, err := u.stat.Do(ctx, r.Actor, r.Path)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			r.Expected = ""
		case err != nil:
			return domain.EntryView{}, err
		default:
			r.Expected = cur.Token
		}
		v, err := u.write.Do(ctx, r)
		if !errors.Is(err, domain.ErrVersionConflict) || try == overwriteTries {
			return v, err
		}
	}
}
