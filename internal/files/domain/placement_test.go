package domain

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func pendingEntry(t *testing.T, owner string, path, content string) Object {
	t.Helper()
	o, err := NewPending(kernelOwner(owner), UseEntry, decl(content), mustPath(t, path), t0, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// placed creates the entry at path holding content, as a live entry.
func placed(t *testing.T, path, content string) (SpaceEntry, Object) {
	t.Helper()
	o := pendingEntry(t, "u1", path, content)
	pl, err := PlaceEntry(Actor{Owner: "u1"}, mustPath(t, path), nil, nil, o, obsOf(content), "", testGrants(t), t0)
	if err != nil {
		t.Fatal(err)
	}
	return *pl.Entry, pl.Objects[0]
}

func TestPlaceEntryCreateAndReplace(t *testing.T) {
	g := testGrants(t)
	user := Actor{Owner: "u1"}
	cur, curObj := placed(t, "a.txt", "v1")
	if curObj.State() != Bound || cur.Token() != FormatEntryToken(curObj.ID(), 1) || cur.FileID() == "" || cur.View().Size != 2 {
		t.Fatalf("created entry %+v object %s", cur.View(), curObj.State())
	}
	next := pendingEntry(t, "u1", "a.txt", "v2!")
	pl, err := PlaceEntry(user, cur.Path(), &cur, &curObj, next, obsOf("v2!"), cur.Token(), g, t0)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Noop || pl.DeleteEntry || pl.Expected != cur.Token() || pl.Entry.Token() != FormatEntryToken(next.ID(), 2) || pl.Entry.FileID() != cur.FileID() {
		t.Fatalf("placement %+v", pl)
	}
	if !slices.Equal(pl.CandidateRelease, []ObjectID{curObj.ID()}) || len(pl.Objects) != 1 ||
		pl.Objects[0].State() != Bound || curObj.State() != Bound {
		t.Fatalf("objects %+v candidates %v curObj %s", pl.Objects, pl.CandidateRelease, curObj.State())
	}
	if pl.Entry.View().Hash != HashOf([]byte("v2!")) {
		t.Fatal("entry did not take the new object's hash")
	}

	// A retry with the placed object is a Noop, whatever token it carries.
	again, err := PlaceEntry(user, cur.Path(), pl.Entry, &pl.Objects[0], pl.Objects[0], nil, cur.Token(), g, t0.Add(2*time.Hour))
	if err != nil || !again.Noop || again.Entry.Token() != pl.Entry.Token() {
		t.Fatalf("retry = %+v, %v; want Noop", again, err)
	}
}

func TestPlaceEntryRejects(t *testing.T) {
	g := testGrants(t)
	user := Actor{Owner: "u1"}
	cur, curObj := placed(t, "a.txt", "v1")
	boundElsewhere := curObj
	tests := []struct {
		name     string
		actor    Actor
		path     string
		withCur  bool
		obj      Object
		obs      *Observed
		expected EntryToken
		now      time.Time
		want     error
	}{
		{"stale token", user, "a.txt", true, pendingEntry(t, "u1", "a.txt", "x"), obsOf("x"), "old", t0, ErrVersionConflict},
		{"create expects empty", user, "a.txt", true, pendingEntry(t, "u1", "a.txt", "x"), obsOf("x"), "", t0, ErrVersionConflict},
		{"new path with token", user, "b.txt", false, pendingEntry(t, "u1", "b.txt", "x"), obsOf("x"), "tok", t0, ErrVersionConflict},
		{"user on read-only prefix", user, ".memory/m", false, pendingEntry(t, "u1", ".memory/m", "x"), obsOf("x"), "", t0, ErrProtectedPrefix},
		{"other consumer prefix", Actor{Owner: "u1", Consumer: ConsumerAgent}, ".memory/m", false,
			pendingEntry(t, "u1", ".memory/m", "x"), obsOf("x"), "", t0, ErrNotFound},
		{"other owner object", user, "b.txt", false, pendingEntry(t, "u2", "b.txt", "x"), obsOf("x"), "", t0, ErrNotFound},
		{"wrong target", user, "b.txt", false, pendingEntry(t, "u1", "c.txt", "x"), obsOf("x"), "", t0, ErrObjectMisbound},
		{"already bound", user, "a.txt", false, boundElsewhere, obsOf("v1"), "", t0, ErrObjectMisbound},
		{"expired", user, "b.txt", false, pendingEntry(t, "u1", "b.txt", "x"), obsOf("x"), "", t0.Add(time.Hour), ErrObjectExpired},
		{"no observation", user, "b.txt", false, pendingEntry(t, "u1", "b.txt", "x"), nil, "", t0, ErrContentMismatch},
		{"content mismatch", user, "b.txt", false, pendingEntry(t, "u1", "b.txt", "x"), obsOf("y"), "", t0, ErrContentMismatch},
	}
	for _, tt := range tests {
		var c *SpaceEntry
		var co *Object
		if tt.withCur {
			c, co = &cur, &curObj
		}
		_, err := PlaceEntry(tt.actor, mustPath(t, tt.path), c, co, tt.obj, tt.obs, tt.expected, g, tt.now)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
	if curObj.State() != Bound {
		t.Fatalf("a rejected placement released the current object: %s", curObj.State())
	}
}

func TestRemoveEntry(t *testing.T) {
	g := testGrants(t)
	cur, curObj := placed(t, "a.txt", "v1")
	tests := []struct {
		name     string
		actor    Actor
		expected EntryToken
		want     error
	}{
		{"stale token", Actor{Owner: "u1"}, "old", ErrVersionConflict},
		{"other owner", Actor{Owner: "u2"}, cur.Token(), ErrNotFound},
		{"owner", Actor{Owner: "u1"}, cur.Token(), nil},
	}
	for _, tt := range tests {
		pl, err := RemoveEntry(tt.actor, cur, curObj, tt.expected, g)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
			continue
		}
		if err == nil && (!pl.DeleteEntry || pl.Path != cur.Path() || len(pl.Objects) != 0 ||
			!slices.Equal(pl.CandidateRelease, []ObjectID{curObj.ID()}) || curObj.State() != Bound) {
			t.Errorf("%s: placement %+v", tt.name, pl)
		}
	}
}

func TestObjectReadable(t *testing.T) {
	g := testGrants(t)
	_, mem := func() (SpaceEntry, Object) {
		o := pendingEntry(t, "u1", ".memory/m", "x")
		pl, err := PlaceEntry(Actor{Owner: "u1", Consumer: ConsumerMemory}, mustPath(t, ".memory/m"), nil, nil, o, obsOf("x"), "", g, t0)
		if err != nil {
			t.Fatal(err)
		}
		return *pl.Entry, pl.Objects[0]
	}()
	pending := pendingEntry(t, "u1", "p", "x")
	tests := []struct {
		name string
		obj  Object
		a    Actor
		want error
	}{
		{"owner reads live", mem, Actor{Owner: "u1"}, nil},
		{"other owner", mem, Actor{Owner: "u2"}, ErrNotFound},
		{"other consumer prefix by id", mem, Actor{Owner: "u1", Consumer: ConsumerAgent}, ErrNotFound},
		{"pending invisible", pending, Actor{Owner: "u1"}, ErrNotFound},
	}
	for _, tt := range tests {
		if err := tt.obj.Readable(tt.a, g); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
}
