package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestMetaTitle(t *testing.T) {
	user := Title{Text: "mine", Source: wire.TitleUser}
	tool := Title{Text: "agent", Source: wire.TitleTool}
	auto := Title{Text: "gen", Source: wire.TitleAuto}
	cases := []struct {
		name      string
		start     *Title
		set       Title
		wantEvent bool
		want      *Title
	}{
		{"none to auto", nil, auto, true, &auto},
		{"auto to auto", &auto, Title{Text: "gen2", Source: wire.TitleAuto}, true, &Title{Text: "gen2", Source: wire.TitleAuto}},
		{"auto to tool", &auto, tool, true, &tool},
		{"tool ignores auto", &tool, auto, false, &tool},
		{"tool to tool", &tool, Title{Text: "agent2", Source: wire.TitleTool}, true, &Title{Text: "agent2", Source: wire.TitleTool}},
		{"tool to user", &tool, user, true, &user},
		{"auto to user", &auto, user, true, &user},
		{"user ignores auto", &user, auto, false, &user},
		{"user ignores tool", &user, tool, false, &user},
		{"user to user", &user, Title{Text: "new", Source: wire.TitleUser}, true, &Title{Text: "new", Source: wire.TitleUser}},
		{"unchanged", &auto, auto, false, &auto},
	}
	for _, c := range cases {
		m := RestoreMeta(MetaSnapshot{Branch: "b", Kind: wire.BranchUser, Title: c.start})
		ev, err := m.SetTitle(c.set)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if (ev != nil) != c.wantEvent || *m.Title() != *c.want {
			t.Errorf("%s: event %v, title %+v, want event %v title %+v", c.name, ev, m.Title(), c.wantEvent, c.want)
		}
	}
}

func TestMetaInheritAndDelete(t *testing.T) {
	parent := &Title{Text: "p", Source: wire.TitleUser}
	if m := NewMeta("b", wire.BranchUser, parent); m.Title() == nil || *m.Title() != *parent {
		t.Errorf("user fork title = %v", m.Title())
	}
	if m := NewMeta("b", wire.BranchDelegate, parent); m.Title() != nil {
		t.Errorf("delegate fork title = %v", m.Title())
	}
	m := NewMeta("b", wire.BranchUser, nil)
	at := time.Unix(100, 0)
	if ev, _ := m.SetPinned(true, at); ev == nil || !ev.Pinned || !ev.At.Equal(at) {
		t.Errorf("pin event = %+v", ev)
	}
	if ev, _ := m.SetPinned(true, at); ev != nil {
		t.Errorf("repeat pin event = %+v", ev)
	}
	if err := m.Delete(at); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPinned(false, at); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("pin after delete: %v", err)
	}
	if _, err := m.SetTitle(*parent); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("title after delete: %v", err)
	}
	if err := m.Delete(at); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("delete twice: %v", err)
	}
	tree := NewTree("t", "o", "b", at)
	if err := CheckWritable(tree, m); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("writable deleted branch: %v", err)
	}
	if _, err := tree.Delete(at); err != nil {
		t.Fatal(err)
	}
	if err := CheckWritable(tree, NewMeta("x", wire.BranchUser, nil)); !errors.Is(err, ErrTreeDeleted) {
		t.Errorf("writable deleted tree: %v", err)
	}
}

func TestTreeAuthorize(t *testing.T) {
	tree := NewTree("t", "o", "b", time.Unix(1, 0))
	if err := tree.Authorize("other"); !errors.Is(err, ErrTreeNotFound) {
		t.Errorf("authorize other owner: %v", err)
	}
	if got := RestoreTree(tree.Snapshot()); got.Snapshot() != tree.Snapshot() {
		t.Errorf("restore = %+v", got.Snapshot())
	}
}
