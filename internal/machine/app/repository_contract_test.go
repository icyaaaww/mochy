package app_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/machinetest"
)

func TestFakeRepository(t *testing.T) {
	w := newWorld(t)
	tx := procAtomic{s: w.store, proc: "repository"}
	machinetest.Run(t, machinetest.Subject{Reader: lockedReader{w.store}, Wakeups: w.store.bus, Tx: tx, Bind: tx.bind, Holds: holds{}, Expire: func(ref kernel.LeaseRef) error {
		w.store.mu.Lock()
		defer w.store.mu.Unlock()
		lease := w.store.st.leases[ref.Key]
		lease.holder = "dead-" + ref.Key
		w.store.st.leases[ref.Key] = lease
		w.store.st.dead[lease.holder] = true
		return nil
	}})
}
