package domain_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
)

func TestEffectiveDefaultLockEnvDualReadsLegacyEnvPolicy(t *testing.T) {
	cases := []struct {
		name string
		spec domain.Spec
		want bool
	}{
		{"default unlocked", domain.Spec{}, false},
		{"explicit default_lock_env", domain.Spec{DefaultLockEnv: true}, true},
		{"legacy env_policy isolated", domain.Spec{EnvPolicy: domain.EnvPolicyIsolated}, true},
		{"legacy env_policy default", domain.Spec{EnvPolicy: domain.EnvPolicyDefault}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.spec.EffectiveDefaultLockEnv(); got != tc.want {
				t.Fatalf("Spec.EffectiveDefaultLockEnv() = %v, want %v", got, tc.want)
			}
		})
	}
}
