package execenv_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

// opener records the Ref it opened.
type opener struct {
	execenv.Provisioner
	opened *execenv.Ref
}

func (o opener) Open(_ context.Context, ref execenv.Ref) (execenv.World, error) {
	*o.opened = ref
	return nil, nil
}

func TestRegistryOpen(t *testing.T) {
	var opened execenv.Ref
	r := execenv.Registry{"vm": opener{opened: &opened}}
	ref := execenv.Ref{Provider: "vm", Handle: "h1"}
	if _, err := r.Open(context.Background(), ref); err != nil || opened != ref {
		t.Errorf("Open(vm) = %v, provider got %v", err, opened)
	}
	if _, err := r.Open(context.Background(), execenv.Ref{Provider: "gone"}); !errors.Is(err, execenv.ErrNotFound) {
		t.Fatalf("unknown provider: err = %v, want execenv.ErrNotFound", err)
	}
}
