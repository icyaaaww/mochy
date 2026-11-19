// Package credenv resolves operator channel keys from environment
// variables. It reads the environment on every call, so a key changes with
// a rolling restart; it only serves names on its allowlist.
package credenv

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// Allow is the allowlist: exact variable names and name prefixes.
type Allow struct {
	Names    []string
	Prefixes []string
}

// Env is the env provider. It holds no values and is safe for concurrent use.
type Env struct{ allow Allow }

var _ app.CredentialSource = (*Env)(nil)

func New(allow Allow) *Env {
	return &Env{allow: Allow{Names: slices.Clone(allow.Names), Prefixes: slices.Clone(allow.Prefixes)}}
}

// Resolve reads the variable named by ref.Payload. An unset or empty
// variable is ErrCredentialNotFound; errors name the variable, never its value.
func (e *Env) Resolve(ctx context.Context, _ domain.Binding, ref domain.CredentialRef) (kernel.Secret, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Secret{}, err
	}
	if ref.Kind != domain.RefEnv {
		return kernel.Secret{}, fmt.Errorf("%w: kind %q", app.ErrUnsupportedRef, ref.Kind)
	}
	name := string(ref.Payload)
	if !e.allowed(name) {
		return kernel.Secret{}, fmt.Errorf("%w: variable %q is not on the allowlist", app.ErrUnsupportedRef, name)
	}
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return kernel.Secret{}, fmt.Errorf("%w: variable %q is unset or empty", app.ErrCredentialNotFound, name)
	}
	return kernel.NewSecret(v), nil
}

func (e *Env) allowed(name string) bool {
	if name == "" {
		return false
	}
	if slices.Contains(e.allow.Names, name) {
		return true
	}
	return slices.ContainsFunc(e.allow.Prefixes, func(p string) bool {
		return p != "" && strings.HasPrefix(name, p)
	})
}
