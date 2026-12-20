//go:build darwin || linux

package fake_test

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/execenvtest"
	"github.com/mochyai/mochy/internal/execenv/fake"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

func TestContract(t *testing.T) {
	for _, tc := range []struct {
		name      string
		givenRoot bool // a machine-like world whose root the provider does not own
	}{
		{"owned root", false},
		{"given root", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execenvtest.Run(t, func(t *testing.T) execenvtest.Subject {
				return subject(t, tc.givenRoot)
			})
		})
	}
}

func subject(t *testing.T, givenRoot bool) execenvtest.Subject {
	dir := t.TempDir()
	b := fake.NewBackend(filepath.Join(dir, "owned"))
	return execenvtest.Subject{
		Provisioner: b.New(),
		NewPeer:     func() execenv.Provisioner { return b.New() },
		Crashing:    func() execenv.Provisioner { return b.Crashing() },
		NewWorld: func(label execenv.Label) (execenv.WorldKey, execenv.Spec) {
			key := "w-" + randHex()
			spec := execenv.Spec{Owner: "owner-1", Label: label}
			if givenRoot {
				spec.Root = filepath.Join(dir, "mounts", key)
			}
			return execenv.WorldKey(key), spec
		},
		Stranger:        "stranger",
		RestartWorld:    b.RestartWorld,
		MakeUnreachable: b.MakeUnreachable,
		Restore:         b.Restore,
		Revoke:          b.Revoke,
		ObserveRead:     b.ObserveRead,
		NotApplicable: contract.NotApplicable{
			"MoveHolder": "the fake's worlds live in this process; there is no holder to move",
			"LoginShell": "scripts run in a non-login shell -c, mirroring the machine provider",
		},
	}
}

func TestOptionalCapabilities(t *testing.T) {
	execenvtest.TestSuspender(t, func(t *testing.T) execenvtest.Subject { return subject(t, false) })
	execenvtest.TestDialer(t, func(t *testing.T) execenvtest.Subject { return subject(t, false) })
	execenvtest.TestRenamer(t, func(t *testing.T) execenvtest.Subject { return subject(t, false) })

	b := fake.NewBackend(t.TempDir())
	p := b.New()
	st, err := p.DaemonStatus(t.Context())
	if err != nil || st.ID == "" || !st.IsolationVerified {
		t.Fatalf("DaemonStatus = %+v, %v", st, err)
	}
}

func randHex() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
