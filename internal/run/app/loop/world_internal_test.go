package loop

import (
	"context"
	"errors"
	"testing"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

type envFake struct {
	w   execenv.World
	err error
}

func (e envFake) Do(context.Context, kernel.BranchID) (execenv.World, error) { return e.w, e.err }

var errBoom = errors.New("boom")

// TestResolveWorld: a branch with no focus has no world, and a mount
// awaiting approval is the machine to approve.
func TestResolveWorld(t *testing.T) {
	var world execenv.World
	await := &envapp.ErrAwaitingApproval{Subject: envdomain.ApprovalSubject{Owner: "o", Branch: "b", Machine: "m1"}}
	for _, c := range []struct {
		name    string
		env     envFake
		subject string
		wantErr error
	}{
		{"focused", envFake{w: world}, "", nil},
		{"no focus has no world", envFake{err: envdomain.ErrNoFocus}, "", nil},
		{"awaiting approval names the machine", envFake{err: await}, "m1", nil},
		{"other errors pass", envFake{err: errBoom}, "", errBoom},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, subject, err := resolveWorld(t.Context(), c.env, "b")
			got := ""
			if subject != nil {
				got = string(subject.Subject.Machine)
			}
			if !errors.Is(err, c.wantErr) || w != nil || got != c.subject {
				t.Fatalf("= %v, %q, %v; want nil, %q, %v", w, got, err, c.subject, c.wantErr)
			}
		})
	}
}
