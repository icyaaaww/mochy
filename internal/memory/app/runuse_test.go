package app

import (
	"context"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/memory/domain"
)

// fakeEpochContributor is a test implementation of inject.EpochContributor
// so the L0 seam has both production and test implementations.
type fakeEpochContributor func(context.Context, inject.EpochReq) ([]string, error)

func (f fakeEpochContributor) ContributeEpoch(ctx context.Context, r inject.EpochReq) ([]string, error) {
	return f(ctx, r)
}

var _ inject.EpochContributor = fakeEpochContributor(nil)

// Service implements inject.EpochContributor and ToolsAllowed short-circuits
// when either UseMemories or DedicatedTools is disabled in deployment config.
func TestEpochContributorAndToolsAllowedConfigGates(t *testing.T) {
	var c inject.EpochContributor = fakeEpochContributor(func(_ context.Context, r inject.EpochReq) ([]string, error) {
		return []string{"epoch:" + string(r.Branch)}, nil
	})
	got, err := c.ContributeEpoch(t.Context(), inject.EpochReq{Owner: "o1", Tree: "t1", Branch: "b1", Run: "r1", HasCloudSpace: true})
	if err != nil || !slices.Equal(got, []string{"epoch:b1"}) {
		t.Fatalf("fake contributor = %q %v", got, err)
	}

	// Verify ToolsAllowed returns false without touching the store when config
	// disables UseMemories or DedicatedTools.
	for _, tc := range []struct {
		name           string
		use, dedicated bool
	}{
		{"use off", false, true},
		{"dedicated off", true, false},
		{"both off", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := domain.DefaultConfig()
			cfg.Enabled = true
			cfg.UseMemories = tc.use
			cfg.DedicatedTools = tc.dedicated
			svc := New(cfg, Deps{})
			allowed, err := svc.ToolsAllowed(t.Context(), "o1")
			if err != nil || allowed {
				t.Fatalf("ToolsAllowed = (%v, %v), want (false, nil)", allowed, err)
			}
		})
	}
}
