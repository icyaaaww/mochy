package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func kernelOwner(s string) kernel.OwnerID { return kernel.OwnerID(s) }

func TestPlanUpload(t *testing.T) {
	g := testGrants(t)
	lim := testLimits(t)
	same := decl("same")
	current := map[Path]EntryView{
		mustPath(t, "same.txt"):     {Path: mustPath(t, "same.txt"), Token: "T1", Size: same.Size, Hash: same.Hash},
		mustPath(t, "changed.txt"):  {Path: mustPath(t, "changed.txt"), Token: "T2", Size: same.Size, Hash: HashOf([]byte("old!"))},
		mustPath(t, ".memory/m.md"): {Path: mustPath(t, ".memory/m.md"), Token: "T3", Size: same.Size, Hash: same.Hash},
	}
	item := func(p string, d Declared) ManifestItem {
		return ManifestItem{Path: p, Size: d.Size, Hash: d.Hash, MediaType: d.MediaType}
	}
	tests := []struct {
		name    string
		it      ManifestItem
		verdict Verdict
		current EntryToken
		reason  error
	}{
		{"same hash and size", item("same.txt", same), Unchanged, "T1", nil},
		{"same content, other media type", ManifestItem{Path: "same.txt", Size: same.Size, Hash: same.Hash, MediaType: "x/y"}, Unchanged, "T1", nil},
		{"changed content", item("changed.txt", same), Upload, "T2", nil},
		{"new file", item("new.txt", same), Upload, "", nil},
		{"unchanged protected needs no write", item(".memory/m.md", same), Unchanged, "T3", nil},
		{"changed protected", item(".memory/m.md", decl("other")), Rejected, "T3", ErrProtectedPrefix},
		{"bad path", item("../x", same), Rejected, "", ErrInvalidPath},
		{"too large", ManifestItem{Path: "big", Size: 51, Hash: same.Hash, MediaType: "a/b"}, Rejected, "", ErrTooLarge},
		{"no hash", ManifestItem{Path: "nohash", Size: 1, MediaType: "a/b"}, Rejected, "", ErrInvalidDeclaration},
	}
	items := make([]ManifestItem, len(tests))
	for i, tt := range tests {
		items[i] = tt.it
	}
	got := PlanUpload(Actor{Owner: "u1"}, items, current, g, lim)
	if len(got) != len(tests) {
		t.Fatalf("got %d items, want %d", len(got), len(tests))
	}
	for i, tt := range tests {
		pi := got[i]
		if pi.Path != tt.it.Path || pi.Verdict != tt.verdict || pi.Current != tt.current || !errors.Is(pi.Reason, tt.reason) {
			t.Errorf("%s: %+v, want verdict %v current %q reason %v", tt.name, pi, tt.verdict, tt.current, tt.reason)
		}
		if pi.Verdict == Upload && (pi.Target.String() != tt.it.Path || pi.Declared.Hash != tt.it.Hash) {
			t.Errorf("%s: upload target %q declared %+v", tt.name, pi.Target, pi.Declared)
		}
	}
}
