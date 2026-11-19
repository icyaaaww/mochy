package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// Port of internal/environment/access_test.go::TestAccessPolicy, with the
// reason each refusal gives.
func TestCheckSandbox(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope SandboxScope
		owner kernel.OwnerID
		tree  kernel.TreeID
		want  error
	}{
		{"auth off", SandboxScope{}, "", "", nil},
		{"auth off, someone's", SandboxScope{Owner: "alice", Tree: "one"}, "bob", "two", nil},
		{"same owner and session", SandboxScope{Auth: true, Owner: "alice", Tree: "one"}, "alice", "one", nil},
		{"ownerless", SandboxScope{Auth: true, Owner: "alice"}, "", "", ErrSandboxNoOwner},
		{"other owner even with cross-session scope", SandboxScope{Auth: true, Owner: "alice", CrossSession: true}, "bob", "", ErrSandboxForeign},
		{"other session", SandboxScope{Auth: true, Owner: "alice", Tree: "one"}, "alice", "two", ErrSandboxOtherSession},
		{"authorized cross-session", SandboxScope{Auth: true, Owner: "alice", Tree: "one", CrossSession: true}, "alice", "two", nil},
		{"the user's own request, any session", SandboxScope{Auth: true, Owner: "alice"}, "alice", "two", nil},
		{"a world with no tree", SandboxScope{Auth: true, Owner: "alice", Tree: "one"}, "alice", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckSandbox(tc.scope, tc.owner, tc.tree); !errors.Is(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Fatalf("CheckSandbox = %v, want %v", got, tc.want)
			}
		})
	}
}
