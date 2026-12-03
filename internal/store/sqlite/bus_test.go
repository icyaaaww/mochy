package sqlite

import (
	"testing"

	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/storetest/bustest"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// busEnv: the SQLite bus serves one process, so every bus stands alone.
func busEnv() bustest.Env {
	return bustest.Env{
		Open: func(t *testing.T, _ string, _ bool) hintbus.Bus {
			b := newBus()
			t.Cleanup(func() { _ = b.Close() })
			return b
		},
		NotApplicable: contract.NotApplicable{
			"Shared": "the bus is in-process and serves one process",
			"Break":  "the bus is in-process and has no connection to lose",
		},
	}
}

func TestBusContract(t *testing.T) {
	t.Parallel()
	bustest.Run(t, busEnv())
}

// TestDegradedBusContract: the degraded bus over the SQLite bus keeps the
// same contract.
func TestDegradedBusContract(t *testing.T) {
	t.Parallel()
	bustest.Run(t, bustest.Degrade(t, busEnv()))
}
