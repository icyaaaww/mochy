package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestParsePath(t *testing.T) {
	seg255 := strings.Repeat("s", MaxSegmentLen)
	long := strings.Repeat(strings.Repeat("a", 99)+"/", 10) + strings.Repeat("b", 24)
	tests := []struct {
		in string
		ok bool
	}{
		{"a", true},
		{"docs/readme.md", true},
		{".memory/notes.md", true},
		{"文件/é.txt", true},
		{"Case/Sensitive", true},
		{seg255, true},
		{long, true},
		{long + "x", false},
		{seg255 + "s", false},
		{"", false},
		{"/a", false},
		{"a/", false},
		{"a//b", false},
		{"./a", false},
		{"a/../b", false},
		{"a\x00b", false},
		{"a\nb", false},
		{"a\xff", false},
	}
	for _, tt := range tests {
		p, err := ParsePath(tt.in)
		if tt.ok && (err != nil || p.String() != tt.in) {
			t.Errorf("ParsePath(%q) = %q, %v; want ok", tt.in, p, err)
		}
		if !tt.ok && !errors.Is(err, ErrInvalidPath) {
			t.Errorf("ParsePath(%q) err = %v, want ErrInvalidPath", tt.in, err)
		}
	}
}

func TestParseDir(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"", "", true},
		{"/", "", true},
		{"docs/", "docs", true},
		{"docs", "docs", true},
		{"docs//", "", false},
		{"../", "", false},
	}
	for _, tt := range tests {
		p, err := ParseDir(tt.in)
		if tt.ok != (err == nil) || p.String() != tt.want {
			t.Errorf("ParseDir(%q) = %q, %v; want %q ok=%v", tt.in, p, err, tt.want, tt.ok)
		}
	}
}

func TestPathWithinAndBase(t *testing.T) {
	p := mustPath(t, "skills/a/SKILL.md")
	tests := []struct {
		dir  string
		want bool
	}{
		{"", true}, {"skills", true}, {"skills/a", true}, {"skills/a/SKILL.md", true},
		{"skill", false}, {"skills/ab", false}, {"other", false},
	}
	for _, tt := range tests {
		d, err := ParseDir(tt.dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Within(d); got != tt.want {
			t.Errorf("Within(%q) = %v, want %v", tt.dir, got, tt.want)
		}
	}
	if p.Base() != "SKILL.md" || mustPath(t, "top").Base() != "top" {
		t.Errorf("Base wrong")
	}
}

func TestParseContentHash(t *testing.T) {
	h := HashOf([]byte("x"))
	got, err := ParseContentHash(h.String())
	if err != nil || got != h {
		t.Fatalf("round trip = %v, %v", got, err)
	}
	for _, bad := range []string{"", "ab", strings.Repeat("z", 64), h.String() + "00"} {
		if _, err := ParseContentHash(bad); !errors.Is(err, ErrInvalidDeclaration) {
			t.Errorf("ParseContentHash(%q) = %v, want ErrInvalidDeclaration", bad, err)
		}
	}
}

func TestObjectIDs(t *testing.T) {
	a, b := NewObjectID(), NewObjectID()
	if a == b {
		t.Fatal("two NewObjectID calls collided")
	}
	if _, err := ParseObjectID(string(a)); err != nil {
		t.Fatalf("NewObjectID %q does not parse: %v", a, err)
	}
	if _, err := ParseObjectID("a/b"); err == nil {
		t.Fatal("ParseObjectID accepted a slash")
	}
	if got := ObjectKey("own", "OID"); got != "u/own/o/OID" {
		t.Fatalf("ObjectKey = %q", got)
	}
}

func mustPath(t *testing.T, s string) Path {
	t.Helper()
	p, err := ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
