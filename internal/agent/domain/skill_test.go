package domain

import "testing"

func TestMergeCatalog(t *testing.T) {
	global := []Skill{{Name: "b", Source: SourceGlobal}, {Name: "a", Source: SourceGlobal}}
	user := []Skill{{Name: "b", Source: SourceUser}, {Name: "c", Source: SourceUser}}
	got := MergeCatalog(global, user)
	want := []Skill{{Name: "a", Source: SourceGlobal}, {Name: "b", Source: SourceUser}, {Name: "c", Source: SourceUser}}
	if len(got) != len(want) {
		t.Fatalf("MergeCatalog = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("MergeCatalog[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(MergeCatalog(nil, nil)) != 0 {
		t.Fatal("MergeCatalog of nothing")
	}
}
