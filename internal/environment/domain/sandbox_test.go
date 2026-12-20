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
		{"isolated caller rejected on personal world even with auth off", SandboxScope{Auth: false, Owner: "alice", Boundary: IsolatedBoundary("b1")}, "alice", "one", ErrIsolatedBoundaryRefused},
		{"isolated caller rejected on personal world with auth on", SandboxScope{Auth: true, Owner: "alice", Tree: "one", CrossSession: true, Boundary: IsolatedBoundary("b1")}, "alice", "one", ErrIsolatedBoundaryRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckSandbox(tc.scope, tc.owner, tc.tree); !errors.Is(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Fatalf("CheckSandbox = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckSandboxBoundaryAuthOnAndOff(t *testing.T) {
	for _, auth := range []bool{false, true} {
		name := "auth=false"
		if auth {
			name = "auth=true"
		}
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				scope  SandboxScope
				owner  kernel.OwnerID
				tree   kernel.TreeID
				target Boundary
				want   error
			}{
				{
					name:   "isolated matches own boundary",
					scope:  SandboxScope{Auth: auth, Owner: "alice", Tree: "t-child", Boundary: IsolatedBoundary("b1")},
					owner:  "alice",
					tree:   "t-root",
					target: IsolatedBoundary("b1"),
					want:   nil,
				},
				{
					name:   "isolated refuses other isolated boundary even with CrossSession",
					scope:  SandboxScope{Auth: auth, Owner: "alice", Tree: "t1", CrossSession: true, Boundary: IsolatedBoundary("b1")},
					owner:  "alice",
					tree:   "t1",
					target: IsolatedBoundary("b2"),
					want:   ErrIsolatedBoundaryRefused,
				},
				{
					name:   "isolated refuses personal target",
					scope:  SandboxScope{Auth: auth, Owner: "alice", Tree: "t1", Boundary: IsolatedBoundary("b1")},
					owner:  "alice",
					tree:   "t1",
					target: PersonalBoundary(),
					want:   ErrIsolatedBoundaryRefused,
				},
				{
					name:   "malformed isolated scope fails closed",
					scope:  SandboxScope{Auth: auth, Owner: "alice", Boundary: Boundary{Trust: TrustIsolated}},
					owner:  "alice",
					target: IsolatedBoundary("b1"),
					want:   ErrIsolatedBoundaryRefused,
				},
				{
					name:   "personal user request accesses own isolated world",
					scope:  SandboxScope{Auth: auth, Owner: "alice"},
					owner:  "alice",
					target: IsolatedBoundary("b1"),
					want:   nil,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got := CheckSandboxBoundary(tc.scope, tc.owner, tc.tree, tc.target)
					if !errors.Is(got, tc.want) || (got == nil) != (tc.want == nil) {
						t.Fatalf("CheckSandboxBoundary = %v, want %v", got, tc.want)
					}
				})
			}
		})
	}

	// Auth=true still enforces owner match even when isolated boundary matches.
	wForeign := World{Owner: "bob", Trust: TrustIsolated, BoundaryID: "b1"}
	err := CheckSandboxWorld(SandboxScope{Auth: true, Owner: "alice", Boundary: IsolatedBoundary("b1")}, wForeign, "")
	if !errors.Is(err, ErrSandboxForeign) {
		t.Fatalf("foreign owner same boundary err = %v, want ErrSandboxForeign", err)
	}
}
