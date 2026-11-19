//go:build darwin || linux

package fake

import (
	"context"
	"os"
	"syscall"

	"github.com/mochyai/mochy/internal/execenv"
)

// Destroy kills every process group and terminal of the world, waits for
// them to end, and removes the root only when the provider created it.
func (p *Provisioner) Destroy(ctx context.Context, ref execenv.Ref) error {
	b := p.b
	b.mu.Lock()
	w, ok := b.worlds[ref.Handle]
	if ref.Provider != ProviderID || !ok || w.destroyed {
		b.mu.Unlock()
		return nil
	}
	if w.down {
		b.mu.Unlock()
		return execenv.ErrUnavailable
	}
	procs, terms := b.forget(w, false)
	b.mu.Unlock()
	if err := endAll(ctx, procs, terms); err != nil {
		return err
	}
	if w.rootOwned {
		return os.RemoveAll(w.root)
	}
	return nil
}

// forget marks w gone, so every later call on its Ref returns ErrNotFound,
// and returns what is still running in it; b.mu must be held. lost marks the
// running processes as vanished without an exit record.
func (b *Backend) forget(w *world, lost bool) ([]*proc, []*terminal) {
	w.destroyed = true
	if b.live[w.key] == w {
		delete(b.live, w.key)
	}
	return b.running(w, lost)
}

// running returns the world's processes and terminals; b.mu must be held.
func (b *Backend) running(w *world, lost bool) ([]*proc, []*terminal) {
	var procs []*proc
	for _, pr := range w.procs {
		if pr.pgid != 0 {
			if lost && pr.exit == nil {
				pr.lost = true
			}
			procs = append(procs, pr)
		}
	}
	var terms []*terminal
	for t := range w.terms {
		terms = append(terms, t)
	}
	b.broadcast()
	return procs, terms
}

// endAll SIGKILLs the process groups, closes the terminals and waits until
// every process is sealed.
func endAll(ctx context.Context, procs []*proc, terms []*terminal) error {
	for _, pr := range procs {
		signalGroup(pr.pgid, syscall.SIGKILL)
	}
	for _, t := range terms {
		t.Close()
	}
	for _, pr := range procs {
		select {
		case <-pr.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// RestartWorld simulates a container or machine reboot: running processes
// die without an exit record (Exit.Lost) while recorded output survives.
func (b *Backend) RestartWorld(ctx context.Context, ref execenv.Ref) error {
	b.mu.Lock()
	w, err := b.lookup(ref)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	procs, terms := b.running(w, true)
	b.mu.Unlock()
	return endAll(ctx, procs, terms)
}

// MakeUnreachable makes every call on the world return ErrUnavailable
// until Restore; processes keep running.
func (b *Backend) MakeUnreachable(ref execenv.Ref) { b.setDown(ref, true) }

// Restore undoes MakeUnreachable.
func (b *Backend) Restore(ref execenv.Ref) { b.setDown(ref, false) }

func (b *Backend) setDown(ref execenv.Ref, down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if w, ok := b.worlds[ref.Handle]; ok {
		w.down = down
		b.broadcast()
	}
}

// Revoke simulates a revoked machine: the world and its keys become
// permanently ErrNotFound and its processes are killed; the root is kept.
func (b *Backend) Revoke(ctx context.Context, ref execenv.Ref) error {
	b.mu.Lock()
	w, ok := b.worlds[ref.Handle]
	if !ok || w.destroyed {
		b.mu.Unlock()
		return nil
	}
	procs, terms := b.forget(w, false)
	b.mu.Unlock()
	return endAll(ctx, procs, terms)
}

// ObserveRead returns a signal closed once a Process.Read waits for output.
// Contract tests subscribe before starting the read whose ordering they test.
func (b *Backend) ObserveRead() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readWait = make(chan struct{})
	return b.readWait
}
