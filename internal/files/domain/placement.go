package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Placement is the pure result of PlaceEntry and RemoveEntry. CandidateRelease
// lists replaced or unlinked object IDs; the app releases an object only after
// confirming zero space entries and zero active references remain under the
// owner namespace lock.
type Placement struct {
	Owner kernel.OwnerID
	// Objects are the newly bound objects to persist.
	Objects []Object
	// Entry is the entry to write; nil when DeleteEntry is set.
	Entry *SpaceEntry
	// DeleteEntry removes the entry at Path.
	DeleteEntry bool
	Path        Path
	// Expected is the entry token the write is conditioned on.
	Expected EntryToken
	// CandidateRelease holds objects whose refcount must be rechecked before
	// transitioning to Released and enqueueing reclaim.
	CandidateRelease []ObjectID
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
		return Placement{Owner: cur.owner, Entry: cur, Path: p, Expected: cur.Token(), Noop: true}, nil
	}
	if err := g.CanWrite(a, newObj.owner, p); err != nil {
		return Placement{}, err
	}
	if !TokenMatches(expected, cur) {
		var got EntryToken
		if cur != nil {
			got = cur.Token()
		}
		return Placement{}, fmt.Errorf("%w: entry %s is at %q, expected %q", ErrVersionConflict, p, got, expected)
	}
	if err := newObj.bind(a.Owner, p, obs, now); err != nil {
		return Placement{}, err
	}
	fileID := NewFileID()
	var version int64 = 1
	createdAt := now
	if cur != nil {
		if cur.fileID != "" {
			fileID = cur.fileID
		}
		version = cur.version + 1
		if version <= 1 {
			version = 2
		}
		if !cur.createdAt.IsZero() {
			createdAt = cur.createdAt
		}
	}
	e := &SpaceEntry{
		owner:     newObj.owner,
		path:      p,
		fileID:    fileID,
		object:    newObj.id,
		version:   version,
		decl:      newObj.decl,
		createdAt: createdAt,
		modified:  now,
	}
	pl := Placement{Owner: newObj.owner, Objects: []Object{newObj}, Entry: e, Path: p, Expected: expected}
	if curObj != nil && curObj.id != newObj.id {
		pl.CandidateRelease = []ObjectID{curObj.id}
	}
	return pl, nil
}

// RemoveEntry deletes cur and records its object as a release candidate.
func RemoveEntry(a Actor, cur SpaceEntry, curObj Object, expected EntryToken, g GrantTable) (Placement, error) {
	if err := g.CanWrite(a, cur.owner, cur.path); err != nil {
		return Placement{}, err
	}
	if !TokenMatches(expected, &cur) {
		return Placement{}, fmt.Errorf("%w: entry %s is at %q, expected %q", ErrVersionConflict, cur.path, cur.Token(), expected)
	}
	return Placement{
		Owner:            cur.owner,
		DeleteEntry:      true,
		Path:             cur.path,
		Expected:         expected,
		CandidateRelease: []ObjectID{curObj.id},
	}, nil
}
