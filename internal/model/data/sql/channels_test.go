package sql

import (
	"errors"
	"reflect"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

func TestChannels(t *testing.T) {
	runMatrix(t, []repoCase{
		{"RoundTrip", channelRoundTrip},
		{"ScopeIsolation", channelScopes},
		{"VersionCAS", channelCAS},
		{"DeleteByVersion", channelDelete},
		{"ListByScope", channelList},
	})
}

func channelRoundTrip(t *testing.T, db store.DB) {
	r := NewChannels(db)
	for _, scope := range []domain.Scope{domain.OwnerScope(owner()), domain.SystemScope()} {
		c := newChannel(t, scope, "main")
		if err := r.Save(t.Context(), c); err != nil {
			t.Fatalf("%v: Save: %v", scope, err)
		}
		if c.Version() != 1 || len(c.Events()) != 0 {
			t.Fatalf("%v: after Save version %d events %d, want 1 and 0", scope, c.Version(), len(c.Events()))
		}
		got, err := r.Get(t.Context(), scope, c.ID())
		if err != nil {
			t.Fatalf("%v: Get: %v", scope, err)
		}
		if !reflect.DeepEqual(got.Snapshot(), c.Snapshot()) {
			t.Fatalf("%v: Get\n got %+v\nwant %+v", scope, got.Snapshot(), c.Snapshot())
		}
	}
}

func channelScopes(t *testing.T, db store.DB) {
	r := NewChannels(db)
	alice, bob := owner(), owner()
	own := newChannel(t, domain.OwnerScope(alice), "alice")
	sys := newChannel(t, domain.SystemScope(), "sys")
	for _, c := range []*domain.Channel{own, sys} {
		if err := r.Save(t.Context(), c); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	tests := []struct {
		name string
		get  func() (*domain.Channel, error)
		want error
	}{
		{"owner gets own", func() (*domain.Channel, error) { return r.Get(t.Context(), domain.OwnerScope(alice), own.ID()) }, nil},
		{"other owner", func() (*domain.Channel, error) { return r.Get(t.Context(), domain.OwnerScope(bob), own.ID()) }, app.ErrNotFound},
		{"system scope on owner row", func() (*domain.Channel, error) { return r.Get(t.Context(), domain.SystemScope(), own.ID()) }, app.ErrNotFound},
		{"owner scope on system row", func() (*domain.Channel, error) { return r.Get(t.Context(), domain.OwnerScope(alice), sys.ID()) }, app.ErrNotFound},
		{"missing", func() (*domain.Channel, error) { return r.Get(t.Context(), domain.SystemScope(), "ch_none") }, app.ErrNotFound},
		{"visible own", func() (*domain.Channel, error) { return r.GetVisible(t.Context(), alice, own.ID()) }, nil},
		{"visible system", func() (*domain.Channel, error) { return r.GetVisible(t.Context(), bob, sys.ID()) }, nil},
		{"invisible other", func() (*domain.Channel, error) { return r.GetVisible(t.Context(), bob, own.ID()) }, app.ErrNotFound},
	}
	for _, tt := range tests {
		_, err := tt.get()
		if !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
			t.Errorf("%s: err %v, want %v", tt.name, err, tt.want)
		}
	}
}

func channelCAS(t *testing.T, db store.DB) {
	r := NewChannels(db)
	scope := domain.OwnerScope(owner())
	c := newChannel(t, scope, "cas")
	if err := r.Save(t.Context(), c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	dup := domain.RestoreChannel(withVersion(c.Snapshot(), 0))
	if err := r.Save(t.Context(), dup); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("second insert: %v, want ErrConflict", err)
	}
	a, _ := r.Get(t.Context(), scope, c.ID())
	b, _ := r.Get(t.Context(), scope, c.ID())
	if err := a.Disable(); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(t.Context(), a); err != nil {
		t.Fatalf("first update: %v", err)
	}
	if err := b.SetLocation(domain.Location{Kind: egressdomain.LocationBrowser}); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(t.Context(), b); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("stale update: %v, want ErrConflict", err)
	}
	got, _ := r.Get(t.Context(), scope, c.ID())
	if got.State() != domain.StateDisabled || got.Version() != 2 || got.Location().Kind != egressdomain.LocationMachine {
		t.Fatalf("after CAS: state %s version %d loc %s", got.State(), got.Version(), got.Location().Kind)
	}
	if b.Version() != 1 {
		t.Fatalf("a lost Save must not advance the version, got %d", b.Version())
	}
}

func withVersion(s domain.ChannelSnapshot, v int) domain.ChannelSnapshot {
	s.Version = v
	return s
}
