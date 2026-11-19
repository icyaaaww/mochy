package credtest

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

func TestMemory(t *testing.T) { Run(t, MemoryFixture) }

// zeroSource behaves as credzero must, to exercise the zero-provider cases.
type zeroSource struct{}

func (zeroSource) Resolve(ctx context.Context, _ domain.Binding, _ domain.CredentialRef) (kernel.Secret, error) {
	return kernel.Secret{}, ctx.Err()
}

func TestZeroShape(t *testing.T) {
	const nothing = "the zero source holds nothing and resolves every ref alike"
	na := contract.NotApplicable{}
	for _, c := range capabilities {
		if c != "Zero" {
			na[c] = nothing
		}
	}
	Run(t, func(*testing.T) Fixture { return Fixture{Source: zeroSource{}, Zero: true, NotApplicable: na} })
}

// Through Credentials, Memory still passes: dispatch adds no behavior.
func TestMemoryThroughCredentials(t *testing.T) {
	Run(t, func(t *testing.T) Fixture {
		f := MemoryFixture(t)
		mem := f.Source.(*Memory)
		f.Source = app.NewCredentials(mem, nil, nil, mem)
		return f
	})
}
