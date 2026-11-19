package sql

import (
	"errors"
	"fmt"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

func channelDelete(t *testing.T, db store.DB) {
	r := NewChannels(db)
	scope := domain.OwnerScope(owner())
	c := newChannel(t, scope, "gone")
	if err := r.Save(t.Context(), c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	stale, _ := r.Get(t.Context(), scope, c.ID())
	if err := c.Disable(); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(t.Context(), c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	stale.Delete()
	if err := r.Save(t.Context(), stale); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("stale delete: %v, want ErrConflict", err)
	}
	c.Delete()
	if err := r.Save(t.Context(), c); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := r.Get(t.Context(), scope, c.ID()); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("Get after delete: %v, want ErrNotFound", err)
	}
}

func channelList(t *testing.T, db store.DB) {
	r := NewChannels(db)
	alice := domain.OwnerScope(owner())
	for _, name := range []string{"b", "a", "c"} {
		if err := r.Save(t.Context(), newChannel(t, alice, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Save(t.Context(), newChannel(t, domain.OwnerScope(owner()), "other")); err != nil {
		t.Fatal(err)
	}
	got, err := r.List(t.Context(), alice)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var names []string
	for _, c := range got {
		names = append(names, c.Name())
	}
	if fmt.Sprint(names) != "[a b c]" {
		t.Fatalf("List names %v, want [a b c]", names)
	}
	none, err := r.List(t.Context(), domain.OwnerScope(owner()))
	if err != nil || len(none) != 0 {
		t.Fatalf("List of an empty scope: %d rows, %v", len(none), err)
	}
}

// TestSealedKeys runs on its own instance: it counts every sealed row.
func TestSealedKeys(t *testing.T) {
	runMatrix(t, []repoCase{{"AcrossBatches", func(t *testing.T, db store.DB) {
		r := NewChannels(db)
		want := map[domain.ChannelID]domain.Binding{}
		for i := range sealedBatch + 1 {
			scope := domain.SystemScope()
			if i%2 == 0 {
				scope = domain.OwnerScope(owner())
			}
			c := newChannel(t, scope, "k")
			if err := r.Save(t.Context(), c); err != nil {
				t.Fatal(err)
			}
			want[c.ID()] = c.CredBinding()
		}
		env, err := domain.NewChannel("ch_env", domain.SystemScope(), "env", "https://e.example.com",
			domain.FormatOpenAI, domain.Location{Kind: egressdomain.LocationServer},
			domain.Credential{Ref: domain.CredentialRef{Kind: domain.RefEnv, Payload: []byte("KEY")}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Save(t.Context(), env); err != nil {
			t.Fatal(err)
		}
		got := map[domain.ChannelID]domain.Binding{}
		for k, err := range r.SealedKeys(t.Context()) {
			if err != nil {
				t.Fatalf("SealedKeys: %v", err)
			}
			if k.Ref.Kind != domain.RefSealed || k.Ref.KeyID != "k1" || len(k.Ref.Payload) == 0 {
				t.Fatalf("bad ref %+v", k.Ref)
			}
			got[k.Binding.ChannelID] = k.Binding
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("SealedKeys yielded %d keys, want %d (env excluded)", len(got), len(want))
		}
		n := 0
		for range r.SealedKeys(t.Context()) {
			n++
			break
		}
		if n != 1 {
			t.Fatalf("early break yielded %d", n)
		}
	}}})
}
