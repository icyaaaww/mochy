//go:build darwin || linux

package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
)

// releaseBlockingWorld's Release reports itself on releasing and then
// blocks until unblock closes, as a release over a silent connection does.
type releaseBlockingWorld struct {
	execenv.World
	once      sync.Once
	releasing chan struct{}
	unblock   chan struct{}
}

func (w *releaseBlockingWorld) Process() execenv.Process {
	return releaseBlockingProcess{w.World.Process(), w}
}

type releaseBlockingProcess struct {
	execenv.Process
	w *releaseBlockingWorld
}

func (p releaseBlockingProcess) Release(ctx context.Context, key execenv.StartKey) error {
	p.w.once.Do(func() { close(p.w.releasing) })
	<-p.w.unblock
	return p.Process.Release(ctx, key)
}

// Port of TestCallEndDoesNotWaitForRelease (main #160): Grep's end, a
// stopped run's too, does not wait to release the search it ran; the
// release still follows.
func TestGrepEndDoesNotWaitForRelease(t *testing.T) {
	s := grepSession(t)
	w := &releaseBlockingWorld{World: s.world, releasing: make(chan struct{}), unblock: make(chan struct{})}
	defer close(w.unblock)
	inv := s.e.inv(app.ToolGrep, jsonArgs(args("pattern", "Hello", "glob", "*.go")))
	inv.World = w
	type ended struct {
		o   toolrt.Outcome
		err error
	}
	end := make(chan ended, 1)
	go func() {
		o, err := s.e.cat.Execute(testCtx(t), inv)
		end <- ended{o, err}
	}()
	select {
	case r := <-end:
		if r.err != nil {
			t.Fatal(r.err)
		}
		wantExact(t, r.o, false, "Found 1 file\na.go")
	case <-time.After(3 * time.Second):
		t.Fatal("Grep's end waited for its release")
	}
	select {
	case <-w.releasing:
	case <-time.After(3 * time.Second):
		t.Fatal("the ended search was never released")
	}
}
