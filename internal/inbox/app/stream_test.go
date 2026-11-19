package app

import (
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
)

func TestStreamEntryCarriesFiles(t *testing.T) {
	it, err := domain.RestoreItem(domain.ItemSnapshot{
		ID:       "it_7",
		Owner:    "o1",
		Branch:   "b1",
		Kind:     domain.Turn,
		Mode:     domain.NextCall,
		Content:  domain.Content{Text: "look", Files: []string{"image/png;u/o1/a.png"}},
		Key:      "sub-7",
		Seq:      7,
		State:    domain.StatePending,
		QueuedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	e := StreamEntry(it)
	if !slices.Equal(e.Files, []string{"image/png;u/o1/a.png"}) {
		t.Fatalf("Files = %v, want [image/png;u/o1/a.png]", e.Files)
	}
	e.Files[0] = "mutated"
	if !slices.Equal(it.Content().Files, []string{"image/png;u/o1/a.png"}) {
		t.Fatalf("item Files mutated to %v", it.Content().Files)
	}
}
