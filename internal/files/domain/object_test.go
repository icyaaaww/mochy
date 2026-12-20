package domain

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func decl(s string) Declared {
	return Declared{Size: int64(len(s)), Hash: HashOf([]byte(s)), MediaType: "text/plain"}
}

func obsOf(s string) *Observed { return &Observed{Size: int64(len(s)), Hash: HashOf([]byte(s))} }

func TestNewPending(t *testing.T) {
	lim := testLimits(t)
	p := mustPath(t, "a.txt")
	tests := []struct {
		name   string
		use    Use
		d      Declared
		target Path
		want   error
	}{
		{"attachment", UseAttachment, decl("x"), Path{}, nil},
		{"entry", UseEntry, decl("x"), p, nil},
		{"entry without target", UseEntry, decl("x"), Path{}, ErrInvalidDeclaration},
		{"attachment with target", UseAttachment, decl("x"), p, ErrInvalidDeclaration},
		{"no hash", UseAttachment, Declared{Size: 1, MediaType: "a/b"}, Path{}, ErrInvalidDeclaration},
		{"no media type", UseAttachment, Declared{Size: 1, Hash: HashOf(nil)}, Path{}, ErrInvalidDeclaration},
		{"negative size", UseAttachment, Declared{Size: -1, Hash: HashOf(nil), MediaType: "a/b"}, Path{}, ErrInvalidDeclaration},
		{"unknown use", Use("x"), decl("x"), Path{}, ErrInvalidDeclaration},
		{"entry at max", UseEntry, Declared{Size: 50, Hash: HashOf(nil), MediaType: "a/b"}, p, nil},
		{"entry over max", UseEntry, Declared{Size: 51, Hash: HashOf(nil), MediaType: "a/b"}, p, ErrTooLarge},
		{"attachment limit is its own", UseAttachment, Declared{Size: 100, Hash: HashOf(nil), MediaType: "a/b"}, Path{}, nil},
	}
	for _, tt := range tests {
		o, err := NewPending("u1", tt.use, tt.d, tt.target, t0, lim)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
			continue
		}
		if err == nil && (o.State() != Pending || !o.ExpiresAt().Equal(t0.Add(time.Hour)) || !o.NeedsObservation() || o.Live()) {
			t.Errorf("%s: object %+v not a fresh pending", tt.name, o.Snapshot())
		}
	}
}

func TestCommitAttachment(t *testing.T) {
	lim := testLimits(t)
	tests := []struct {
		name string
		use  Use
		obs  Observed
		now  time.Time
		want error
	}{
		{"matches", UseAttachment, *obsOf("hello"), t0, nil},
		{"size differs", UseAttachment, Observed{Size: 4, Hash: HashOf([]byte("hello"))}, t0, ErrContentMismatch},
		{"hash differs", UseAttachment, *obsOf("hellx"), t0, ErrContentMismatch},
		{"at expiry", UseAttachment, *obsOf("hello"), t0.Add(time.Hour), ErrObjectExpired},
		{"entry object", UseEntry, *obsOf("hello"), t0, ErrObjectMisbound},
	}
	for _, tt := range tests {
		target := Path{}
		if tt.use == UseEntry {
			target = mustPath(t, "a")
		}
		o, err := NewPending("u1", tt.use, decl("hello"), target, t0, lim)
		if err != nil {
			t.Fatal(err)
		}
		err = o.Commit(tt.obs, tt.now)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
		if wantLive := tt.want == nil; o.Live() != wantLive || o.NeedsObservation() == wantLive {
			t.Errorf("%s: state %s after commit", tt.name, o.State())
		}
		if tt.want == nil {
			if err := o.Commit(tt.obs, tt.now); !errors.Is(err, ErrObjectMisbound) {
				t.Errorf("%s: second commit = %v, want ErrObjectMisbound", tt.name, err)
			}
		}
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	o, err := NewPending("u1", UseEntry, decl("x"), mustPath(t, "d/a"), t0, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := RestoreObject(o.Snapshot()); got != o {
		t.Fatalf("restore = %+v, want %+v", got, o)
	}
	e := SpaceEntry{owner: "u1", path: mustPath(t, "d/a"), fileID: NewFileID(), object: o.ID(), version: 1, decl: decl("x")}
	if got := RestoreEntry(e.View()); got != e {
		t.Fatalf("restore entry = %+v, want %+v", got, e)
	}
}

func TestReclaimStep(t *testing.T) {
	lim := testLimits(t)
	at := func(s ObjectState) Object {
		o, _ := NewPending("u1", UseAttachment, decl("x"), Path{}, t0, lim)
		s0 := o.Snapshot()
		s0.State = s
		return RestoreObject(s0)
	}
	tests := []struct {
		name      string
		state     ObjectState
		now       time.Time
		kind      ReclaimKind
		after     ObjectState
		wantRetry time.Time
	}{
		{"committed kept", Committed, t0.Add(2 * time.Hour), Keep, Committed, time.Time{}},
		{"bound kept", Bound, t0.Add(2 * time.Hour), Keep, Bound, time.Time{}},
		{"pending early", Pending, t0, RetryAt, Pending, t0.Add(time.Hour)},
		{"pending due", Pending, t0.Add(time.Hour), PersistExpired, Expired, time.Time{}},
		{"expired", Expired, t0, DeleteBlobThenRow, Expired, time.Time{}},
		{"released", Released, t0, DeleteBlobThenRow, Released, time.Time{}},
	}
	for _, tt := range tests {
		o := at(tt.state)
		a := o.ReclaimStep(tt.now)
		if a.Kind != tt.kind || !a.At.Equal(tt.wantRetry) || o.State() != tt.after {
			t.Errorf("%s: action %+v state %s, want %v at %v state %s", tt.name, a, o.State(), tt.kind, tt.wantRetry, tt.after)
		}
	}
}
