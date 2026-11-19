package sql

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

func catalogDelete(t *testing.T, db store.DB) {
	r := NewCatalog(db)
	scope := domain.OwnerScope(owner())
	m := newModel(t, scope, "del")
	if err := m.Bind(domain.ModelBinding{Channel: "ch_a", Upstream: "u"}, scope); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		scope   domain.Scope
		version int
		want    error
	}{
		{"stale version", scope, 0, app.ErrConflict},
		{"other scope sees nothing", domain.OwnerScope(owner()), 1, nil},
		{"current version", scope, 1, nil},
		{"already gone", scope, 1, nil},
	}
	for _, tt := range tests {
		if err := r.Delete(t.Context(), tt.scope, m.ID(), tt.version); !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
			t.Fatalf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	// Re-creating the id must not inherit the deleted model's bindings.
	if err := r.Save(t.Context(), newModelWithID(t, m.ID(), scope)); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(t.Context(), scope, m.ID())
	if err != nil || len(got.Bindings()) != 0 {
		t.Fatalf("recreated model: bindings %v, err %v", got.Bindings(), err)
	}
}
