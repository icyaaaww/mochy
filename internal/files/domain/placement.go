package domain

import (
	"fmt"
	"time"
)

// Placement is the pure result of PlaceEntry and RemoveEntry. The app
// persists it in one Apply and enqueues a reclaim for each Released ID.
type Placement struct {
	// Objects are the changed objects: the new one and the released one.
	Objects []Object
	// Entry is the entry to write; nil when DeleteEntry is set.
	Entry *SpaceEntry
	// DeleteEntry removes the entry at Path.
	DeleteEntry bool
	Path        Path
	// Expected is the entry token the write is conditioned on.
	Expected EntryToken
	Released []ObjectID
	// Noop: the entry already points at the object; nothing to write.
	Noop bool
}

// PlaceEntry is the single rule for writing an entry, shared by upload
// commit and server-side writes. cur and curObj are the present entry and
// its object, nil when the path is empty. obs is required unless the
// placement turns out to be a retry of one already done.
func PlaceEntry(a Actor, p Path, cur *SpaceEntry, curObj *Object, newObj Object, obs *Observed,
	expected EntryToken, g GrantTable, now time.Time) (Placement, error) {
	if cur != nil && cur.object == newObj.id && newObj.state == Bound {
		return Placement{Entry: cur, Path: p, Expected: cur.Token(), Noop: true}, nil
	}
	if err := g.CanWrite(a, newObj.owner, p); err != nil {
		return Placement{}, err
	}
	if got := tokenOf(cur); expected != got {
		return Placement{}, fmt.Errorf("%w: entry %s is at %q, expected %q", ErrVersionConflict, p, got, expected)
	}
	if err := newObj.bind(a.Owner, p, obs, now); err != nil {
		return Placement{}, err
	}
	e := &SpaceEntry{owner: newObj.owner, path: p, object: newObj.id, decl: newObj.decl, modified: now}
	pl := Placement{Objects: []Object{newObj}, Entry: e, Path: p, Expected: expected}
	if curObj != nil {
		curObj.release()
		pl.Objects = append(pl.Objects, *curObj)
		pl.Released = []ObjectID{curObj.id}
	}
	return pl, nil
}

// RemoveEntry deletes cur and releases its object.
func RemoveEntry(a Actor, cur SpaceEntry, curObj Object, expected EntryToken, g GrantTable) (Placement, error) {
	if err := g.CanWrite(a, cur.owner, cur.path); err != nil {
		return Placement{}, err
	}
	if expected != cur.Token() {
		return Placement{}, fmt.Errorf("%w: entry %s is at %q, expected %q", ErrVersionConflict, cur.path, cur.Token(), expected)
	}
	curObj.release()
	return Placement{Objects: []Object{curObj}, DeleteEntry: true, Path: cur.path,
		Expected: expected, Released: []ObjectID{curObj.id}}, nil
}
