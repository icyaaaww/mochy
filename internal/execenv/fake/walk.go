//go:build darwin || linux

package fake

import (
	"context"

	"github.com/mochyai/mochy/internal/execenv"
)

func (f fsys) Walk(ctx context.Context, t execenv.Target, spec execenv.WalkSpec) (execenv.WalkResult, error) {
	if _, err := f.root(); err != nil {
		return execenv.WalkResult{}, err
	}
	return execenv.WalkHost(ctx, nil, t.Path, spec)
}
