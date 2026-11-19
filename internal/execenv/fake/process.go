//go:build darwin || linux

package fake

import (
	"context"
	"fmt"
	"os"

	"github.com/mochyai/mochy/internal/execenv"
)

// proc is the shim's record of one StartKey: claimed and started under one
// lock hold, so no key is ever claimed without its process.
type proc struct {
	out  []byte
	exit *execenv.Exit // set at the seal
	pgid int           // 0 when nothing runs (fenced, or exec failed)
	lost bool          // the world restarted under it
	done chan struct{} // closed at the seal
	pty  *os.File      // the terminal's master; nil without TTY
}

func sealed(e execenv.Exit, out []byte) *proc {
	pr := &proc{out: out, exit: &e, done: make(chan struct{})}
	close(pr.done)
	return pr
}

type process struct{ v *view }

// world returns the live world behind the view; b.mu must be held.
func (x process) world() (*world, error) { return x.v.p.b.lookup(x.v.ref) }

func (x process) Start(ctx context.Context, key execenv.StartKey, c execenv.Cmd) error {
	if key == "" || (len(c.Argv) == 0) == (c.Script == "") {
		return fmt.Errorf("fake: start needs a key and exactly one of argv and script")
	}
	if len(c.Stdin) > execenv.MaxStdin {
		return fmt.Errorf("fake: stdin is %d bytes, over %d", len(c.Stdin), execenv.MaxStdin)
	}
	b := x.v.p.b
	b.mu.Lock()
	defer b.mu.Unlock()
	w, err := x.world()
	if err != nil {
		return err
	}
	if _, ok := w.procs[key]; ok {
		return nil
	}
	// Like a shim that claimed the key and then failed to exec.
	pr, err := b.spawn(w, c)
	if err != nil {
		w.procs[key] = sealed(execenv.Exit{Code: 127}, []byte("fake: "+err.Error()+"\n"))
	} else {
		w.procs[key] = pr
	}
	b.broadcast()
	if x.v.p.crash {
		return ErrCrashed
	}
	return nil
}

func (x process) Read(ctx context.Context, key execenv.StartKey, off int64, max int) (execenv.Chunk, error) {
	if off < 0 || max <= 0 {
		return execenv.Chunk{}, fmt.Errorf("fake: read off %d max %d", off, max)
	}
	b := x.v.p.b
	for {
		b.mu.Lock()
		w, err := x.world()
		if err != nil {
			b.mu.Unlock()
			return execenv.Chunk{}, err
		}
		pr, ok := w.procs[key]
		if !ok {
			b.mu.Unlock()
			return execenv.Chunk{}, execenv.ErrNotFound
		}
		if off > int64(len(pr.out)) {
			b.mu.Unlock()
			return execenv.Chunk{}, fmt.Errorf("fake: read off %d past %d", off, len(pr.out))
		}
		if n := min(int64(len(pr.out))-off, int64(max)); n > 0 || pr.exit != nil {
			c := execenv.Chunk{Data: append([]byte(nil), pr.out[off:off+n]...), Next: off + n}
			if pr.exit != nil && c.Next == int64(len(pr.out)) {
				e := *pr.exit
				c.Exit = &e
			}
			b.mu.Unlock()
			return c, nil
		}
		if b.readWait != nil {
			close(b.readWait)
			b.readWait = nil
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return execenv.Chunk{}, ctx.Err()
		}
	}
}

func (x process) Wait(ctx context.Context, key execenv.StartKey) (execenv.Exit, error) {
	b := x.v.p.b
	for {
		b.mu.Lock()
		w, err := x.world()
		if err != nil {
			b.mu.Unlock()
			return execenv.Exit{}, err
		}
		pr, ok := w.procs[key]
		if !ok {
			b.mu.Unlock()
			return execenv.Exit{}, execenv.ErrNotFound
		}
		if pr.exit != nil {
			e := *pr.exit
			b.mu.Unlock()
			return e, nil
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return execenv.Exit{}, ctx.Err()
		}
	}
}
