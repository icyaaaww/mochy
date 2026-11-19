package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestIsAdmin(t *testing.T) {
	allow := Allowlist(oidcRef)
	other := SubjectRef{Issuer: oidcRef.Issuer, Subject: "u-2"}
	otherIssuer := SubjectRef{Issuer: "https://evil.example", Subject: oidcRef.Subject}
	cases := []struct {
		name string
		rule AdminRule
		ref  SubjectRef
		want bool
	}{
		{"sole user", SoleUser(), singleRef, true},
		{"listed", allow, oidcRef, true},
		{"not listed", allow, other, false},
		{"same subject other issuer", allow, otherIssuer, false},
		{"empty allowlist", Allowlist(), oidcRef, false},
		{"zero rule", AdminRule{}, oidcRef, false},
		{"single kind ignores allowlist", RuleFor(KindSingle, Allowlist()), singleRef, true},
		{"oidc kind uses allowlist", RuleFor(KindOIDC, Allowlist()), oidcRef, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsAdmin(c.rule, c.ref); got != c.want {
				t.Fatalf("IsAdmin = %v", got)
			}
		})
	}
}

func TestResolvePrincipal(t *testing.T) {
	acc, _, _ := Register(oidcRef, "o1", "Ann")
	got := ResolvePrincipal(acc, Allowlist(oidcRef))
	want := kernel.Principal{Owner: "o1", Subject: "u-1", DisplayName: "Ann", Admin: true}
	if got != want {
		t.Fatalf("principal = %+v", got)
	}
}

func TestBuiltinCredential(t *testing.T) {
	var c BuiltinCredential
	if _, err := c.ChangePassword(true, "h2"); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("change uninitialized: %v", err)
	}
	if _, err := c.Issue(time.Unix(0, 0)); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("issue uninitialized: %v", err)
	}
	if _, err := c.Initialize("admin", "h1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Initialize("admin", "h1"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("re-initialize: %v", err)
	}
	if _, err := c.ChangePassword(false, "h2"); !errors.Is(err, ErrWrongPassword) || c.Hash() != "h1" {
		t.Fatalf("wrong old: %v hash %q", err, c.Hash())
	}
	if ev, err := c.ChangePassword(true, "h2"); err != nil || ev.Subject != "admin" || c.Hash() != "h2" {
		t.Fatalf("change: %v %+v", err, ev)
	}
}

func TestValidateSession(t *testing.T) {
	now := time.Unix(1000, 0)
	var cred BuiltinCredential
	cred.Initialize("admin", "h")
	s, err := cred.Issue(now)
	if err != nil || s.Ref != (SubjectRef{Issuer: SingleIssuer, Subject: "admin"}) {
		t.Fatalf("issue = %+v, %v", s, err)
	}
	other := s
	other.Ref.Subject = "other"
	cases := []struct {
		name string
		s    Session
		cred BuiltinCredential
		now  time.Time
		err  error
	}{
		{"valid", s, cred, now.Add(SessionIdle - time.Second), nil},
		{"idle", s, cred, now.Add(SessionIdle), ErrSessionExpired},
		{"subject mismatch", other, cred, now, ErrSessionExpired},
		{"not initialized", s, BuiltinCredential{}, now, ErrNotInitialized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := ValidateSession(c.s, c.cred, c.now); !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
		})
	}
}
