package domain

import (
	"errors"
	"strings"
	"testing"
)

var (
	singleRef = SubjectRef{Issuer: SingleIssuer, Subject: "local"}
	oidcRef   = SubjectRef{Issuer: "https://idp.example", Subject: "u-1"}
)

func TestRegister(t *testing.T) {
	long := strings.Repeat("名", 70)
	cases := []struct {
		name    string
		ref     SubjectRef
		claim   string
		err     error
		display DisplayName
	}{
		{"single", singleRef, " Ann ", nil, "Ann"},
		{"oidc without a name falls back to the subject", oidcRef, "", nil, "u-1"},
		{"blank name falls back", oidcRef, "   ", nil, "u-1"},
		{"long name truncated", oidcRef, long, nil, DisplayName(strings.Repeat("名", 64))},
		{"empty issuer", SubjectRef{Subject: "x"}, "", ErrInvalidSubjectRef, ""},
		{"empty subject", SubjectRef{Issuer: SingleIssuer}, "", ErrInvalidSubjectRef, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			acc, ev, err := Register(c.ref, "o1", c.claim)
			if !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if err != nil {
				return
			}
			if acc.DisplayName() != c.display || acc.Avatar() != (AvatarRef{}) || acc.Owner() != "o1" {
				t.Fatalf("account = %+v", acc.Snapshot())
			}
			if ev.Owner != "o1" || ev.Ref != c.ref || ev.Kind != c.ref.Issuer.Kind() {
				t.Fatalf("event = %+v", ev)
			}
		})
	}
}

// A login fills the name only while the account still shows the subject
// it fell back to; a name the deployment holds is never overwritten.
func TestFillName(t *testing.T) {
	cases := []struct {
		name    string
		start   string
		claim   string
		changed bool
		want    DisplayName
	}{
		{"empty account takes the claim", "", "Ann", true, "Ann"},
		{"empty claim leaves it", "", "  ", false, "u-1"},
		{"own name kept", "Bob", "Ann", false, "Bob"},
		{"same as the claim", "Ann", "Ann", false, "Ann"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			acc, _, _ := Register(oidcRef, "o1", c.start)
			ev, ok := acc.FillName(c.claim)
			if ok != c.changed || acc.DisplayName() != c.want {
				t.Fatalf("ok=%v account=%+v", ok, acc.Snapshot())
			}
			if ok && (ev.DisplayName != c.want || ev.Owner != "o1") {
				t.Fatalf("event = %+v", ev)
			}
		})
	}
}

func TestSetDisplayName(t *testing.T) {
	cases := []struct {
		name    string
		ref     SubjectRef
		input   string
		err     error
		changed bool
	}{
		{"local set", singleRef, " Bob ", nil, true},
		{"unchanged", singleRef, "Ann", nil, false},
		{"empty rejected", singleRef, "  ", ErrInvalidDisplayName, false},
		{"too long rejected not truncated", singleRef, strings.Repeat("a", 65), ErrInvalidDisplayName, false},
		{"exactly max accepted", singleRef, strings.Repeat("a", 64), nil, true},
		{"oidc account edits its own name", oidcRef, "Bob", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			acc, _, _ := Register(c.ref, "o1", "Ann")
			_, ok, err := acc.SetDisplayName(c.input)
			if !errors.Is(err, c.err) || (c.err == nil) != (err == nil) || ok != c.changed {
				t.Fatalf("ok=%v err=%v, want %v %v", ok, err, c.changed, c.err)
			}
			if err != nil && acc.DisplayName() != "Ann" {
				t.Fatalf("failed command mutated name to %q", acc.DisplayName())
			}
		})
	}
}

// A time zone is a name: "" and "Local" are not; setting the same zone
// changes nothing, and the zone survives the stored snapshot.
func TestSetTimeZone(t *testing.T) {
	z, err := ParseTimeZone("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	acc, _, err := Register(singleRef, "o1", "Ann")
	if err != nil {
		t.Fatal(err)
	}
	ev, changed := acc.SetTimeZone(z)
	if !changed || ev.TimeZone != z || acc.TimeZone() != z {
		t.Fatalf("set: %+v %v %q", ev, changed, acc.TimeZone())
	}
	if _, changed := acc.SetTimeZone(z); changed {
		t.Fatal("the same zone changed the account")
	}
	if got := RestoreAccount(acc.Snapshot()); got.TimeZone() != z {
		t.Fatalf("restored zone %q", got.TimeZone())
	}
}
