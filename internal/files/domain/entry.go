package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// SpaceEntry is a mutable path in an owner's space pointing at one bound
// entry object. It has no exported write command: PlaceEntry and
// RemoveEntry are the only writers.
type SpaceEntry struct {
	owner    kernel.OwnerID
	path     Path
	object   ObjectID
	decl     Declared
	modified time.Time
}

// EntryView is the inline projection of a SpaceEntry, also its snapshot.
// Modified is when the path last took an object, zero for an entry written
// before it was kept; MD5 is zero when the object's digest is not known.
type EntryView struct {
	Owner     kernel.OwnerID
	Path      Path
	Token     EntryToken
	Size      int64
	Hash      ContentHash
	MD5       MD5Sum
	MediaType string
	Modified  time.Time
}

// RestoreEntry rebuilds an entry read back from storage.
func RestoreEntry(v EntryView) SpaceEntry {
	return SpaceEntry{owner: v.Owner, path: v.Path, object: ObjectID(v.Token),
		decl: Declared{Size: v.Size, Hash: v.Hash, MD5: v.MD5, MediaType: v.MediaType}, modified: v.Modified}
}

// View returns the projection, which is also the persisted form.
func (e SpaceEntry) View() EntryView {
	return EntryView{Owner: e.owner, Path: e.path, Token: e.Token(), Size: e.decl.Size, Hash: e.decl.Hash,
		MD5: e.decl.MD5, MediaType: e.decl.MediaType, Modified: e.modified}
}

func (e SpaceEntry) Owner() kernel.OwnerID { return e.owner }
func (e SpaceEntry) Path() Path            { return e.path }
func (e SpaceEntry) Object() ObjectID      { return e.object }
func (e SpaceEntry) Key() string           { return ObjectKey(e.owner, e.object) }

// Token is the CAS token: the current ObjectID.
func (e SpaceEntry) Token() EntryToken { return EntryToken(e.object) }

// Readable checks owner and read access.
func (e SpaceEntry) Readable(a Actor, g GrantTable) error { return g.CanRead(a, e.owner, e.path) }

func tokenOf(e *SpaceEntry) EntryToken {
	if e == nil {
		return ""
	}
	return e.Token()
}
