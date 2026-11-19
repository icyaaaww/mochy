package domain

import (
	"errors"
	"testing"
	"time"
)

func testGrants(t *testing.T) GrantTable {
	t.Helper()
	g, err := NewGrantTable(
		Grant{Prefix: ".memory/", Consumer: ConsumerMemory, UserAccess: ReadOnly},
		Grant{Prefix: "skills/", Consumer: ConsumerAgent, UserAccess: ReadWrite},
		Grant{Prefix: ".profile", Consumer: ConsumerIdentity, UserAccess: ReadOnly},
	)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestNewGrantTableRejects(t *testing.T) {
	tests := []struct {
		name   string
		grants []Grant
		want   error
	}{
		{"same prefix", []Grant{{Prefix: "a/", Consumer: "x"}, {Prefix: "a", Consumer: "y"}}, ErrGrantOverlap},
		{"nested prefix", []Grant{{Prefix: "a/", Consumer: "x"}, {Prefix: "a/b/", Consumer: "y"}}, ErrGrantOverlap},
		{"root prefix", []Grant{{Prefix: "/", Consumer: "x"}}, ErrInvalidPath},
		{"bad prefix", []Grant{{Prefix: "../", Consumer: "x"}}, ErrInvalidPath},
	}
	for _, tt := range tests {
		if _, err := NewGrantTable(tt.grants...); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
	if _, err := NewGrantTable(Grant{Prefix: "a/"}); err == nil {
		t.Error("empty consumer accepted")
	}
	if _, err := NewGrantTable(Grant{Prefix: "ab/", Consumer: "x"}, Grant{Prefix: "a/", Consumer: "y"}); err != nil {
		t.Errorf("sibling prefixes rejected: %v", err)
	}
}

func TestAccessPolicy(t *testing.T) {
	g := testGrants(t)
	user := Actor{Owner: "u1"}
	mem := Actor{Owner: "u1", Consumer: ConsumerMemory}
	agent := Actor{Owner: "u1", Consumer: ConsumerAgent}
	other := Actor{Owner: "u2"}
	tests := []struct {
		name      string
		a         Actor
		path      string
		read, wrt error
	}{
		{"user plain file", user, "docs/a", nil, nil},
		{"user reads memory, cannot write", user, ".memory/a", nil, ErrProtectedPrefix},
		{"user writes skills", user, "skills/s/SKILL.md", nil, nil},
		{"user profile read-only", user, ".profile/avatar", nil, ErrProtectedPrefix},
		{"memory writes its prefix", mem, ".memory/a", nil, nil},
		{"memory cannot see agent prefix", mem, "skills/s", ErrNotFound, ErrNotFound},
		{"agent cannot see memory", agent, ".memory/a", ErrNotFound, ErrNotFound},
		{"consumer plain file", agent, "docs/a", nil, nil},
		{"other owner", other, "docs/a", ErrNotFound, ErrNotFound},
		{"other owner protected", other, ".memory/a", ErrNotFound, ErrNotFound},
		{"lookalike prefix is plain", mem, "skillsx/a", nil, nil},
	}
	for _, tt := range tests {
		p := mustPath(t, tt.path)
		if err := g.CanRead(tt.a, "u1", p); !errors.Is(err, tt.read) {
			t.Errorf("%s: CanRead = %v, want %v", tt.name, err, tt.read)
		}
		if err := g.CanWrite(tt.a, "u1", p); !errors.Is(err, tt.wrt) {
			t.Errorf("%s: CanWrite = %v, want %v", tt.name, err, tt.wrt)
		}
	}
}

func testLimits(t *testing.T) Limits {
	t.Helper()
	l, err := NewLimits(map[Use]int64{UseAttachment: 100, UseEntry: 50}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNewLimits(t *testing.T) {
	tests := []struct {
		name string
		max  map[Use]int64
		ttl  time.Duration
		ok   bool
	}{
		{"valid", map[Use]int64{UseAttachment: 1, UseEntry: 1}, time.Second, true},
		{"missing entry", map[Use]int64{UseAttachment: 1}, time.Second, false},
		{"zero attachment", map[Use]int64{UseAttachment: 0, UseEntry: 1}, time.Second, false},
		{"zero ttl", map[Use]int64{UseAttachment: 1, UseEntry: 1}, 0, false},
	}
	for _, tt := range tests {
		if _, err := NewLimits(tt.max, tt.ttl); (err == nil) != tt.ok {
			t.Errorf("%s: err = %v, want ok=%v", tt.name, err, tt.ok)
		}
	}
}
