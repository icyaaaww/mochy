package web

import (
	"errors"
	"fmt"
	"testing"
)

type refused struct{ blocked bool }

func (r refused) Error() string { return "refused" }
func (r refused) Blocked() bool { return r.blocked }

func TestIsBlocked(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("x"), false},
		{"blocked", refused{true}, true},
		{"wrapped blocked", fmt.Errorf("dial: %w", refused{true}), true},
		{"Blocked false", refused{false}, false},
	}
	for _, tc := range cases {
		if got := IsBlocked(tc.err); got != tc.want {
			t.Errorf("%s: IsBlocked = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestErrorUnwrapAndText(t *testing.T) {
	cause := errors.New("connection refused")
	err := fmt.Errorf("fetch: %w", &Error{Kind: KindUnreachable, Err: cause})
	if !errors.Is(err, cause) {
		t.Error("errors.Is does not reach the cause")
	}
	var we *Error
	if !errors.As(err, &we) || we.Kind != KindUnreachable {
		t.Errorf("errors.As = %v", we)
	}
	for _, tc := range []struct {
		err  *Error
		want string
	}{
		{&Error{Kind: KindBlocked, Err: cause}, "web: blocked: connection refused"},
		{&Error{Kind: KindInvalid}, "web: invalid"},
		{&Error{}, "web: unknown"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
}
