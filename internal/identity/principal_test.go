package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestRequireAdmin(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"no principal", context.Background(), ErrNotAdmin},
		{"zero principal", WithPrincipal(context.Background(), kernel.Principal{}), ErrNotAdmin},
		{"non-admin", WithPrincipal(context.Background(), kernel.Principal{Owner: "o1", Subject: "s1"}), ErrNotAdmin},
		{"admin", WithPrincipal(context.Background(), kernel.Principal{Owner: "o1", Subject: "s1", Admin: true}), nil},
		{"inner non-admin shadows admin", WithPrincipal(
			WithPrincipal(context.Background(), kernel.Principal{Owner: "o1", Admin: true}),
			kernel.Principal{Owner: "o2"}), ErrNotAdmin},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := RequireAdmin(c.ctx); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("RequireAdmin = %v, want %v", err, c.want)
			}
		})
	}
}

func TestPrincipalFrom(t *testing.T) {
	if _, ok := PrincipalFrom(context.Background()); ok {
		t.Fatal("PrincipalFrom on empty ctx reported a principal")
	}
	want := kernel.Principal{Owner: "o1", Subject: "s1", DisplayName: "n", Admin: true}
	got, ok := PrincipalFrom(WithPrincipal(context.Background(), want))
	if !ok || got != want {
		t.Fatalf("PrincipalFrom = %+v, %v; want %+v, true", got, ok, want)
	}
}

func TestSentinelsDistinct(t *testing.T) {
	if errors.Is(ErrRejected, ErrUndetermined) || errors.Is(ErrUndetermined, ErrRejected) {
		t.Fatal("ErrRejected and ErrUndetermined must not match each other")
	}
}
