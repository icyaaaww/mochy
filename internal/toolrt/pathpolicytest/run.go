// Package pathpolicytest checks the per-run isolation of PathPolicyResolver.
package pathpolicytest

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/toolrt"
)

// Run checks a resolver configured to restrict one source to root. Other
// sources on the same branch must not inherit its root or execution world.
func Run(t *testing.T, resolver toolrt.PathPolicyResolver, restricted toolrt.PathPolicyReq, root toolrt.PathRule, world execenv.World) {
	t.Helper()
	resolve := func(req toolrt.PathPolicyReq) *toolrt.PathPolicy {
		t.Helper()
		p, err := resolver.ResolvePathPolicy(t.Context(), req)
		if err != nil {
			t.Fatalf("ResolvePathPolicy(%+v): %v", req, err)
		}
		return p
	}

	inside := root.Prefix + "/note.md"
	outside := root.Prefix + "-other/note.md"
	p := resolve(restricted)
	otherKind, otherID := restricted, restricted
	otherKind.Run, otherKind.SourceKind = "other-kind", ""
	otherID.Run, otherID.SourceID = "other-id", ""
	for _, req := range []toolrt.PathPolicyReq{otherKind, otherID} {
		q := resolve(req)
		if q != nil && q.World != nil {
			t.Fatalf("%s inherited a world", req.Run)
		}
		if err := q.Check(root.Space, toolrt.PathRead, outside); err != nil {
			t.Fatalf("%s inherited a restriction: %v", req.Run, err)
		}
	}

	// Resolving a different run must leave the first result intact.
	if p == nil || p.World != world {
		t.Fatalf("restricted policy = %+v, want policy with world %T", p, world)
	}
	for _, op := range []toolrt.PathOp{toolrt.PathRead, toolrt.PathWrite} {
		if err := p.Check(root.Space, op, inside); err != nil {
			t.Fatalf("op %d inside %q: %v", op, root.Prefix, err)
		}
		if err := p.Check(root.Space, op, outside); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Fatalf("op %d outside %q = %v, want ErrPathDenied", op, root.Prefix, err)
		}
	}
}
