//go:build darwin || linux

package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
)

// session is one model context: every file tool result stays visible, as
// in a conversation without compaction, and feeds the next call's Files.
type session struct {
	e       *env
	world   execenv.World
	results []tool.FileResult
	calls   int
}

func newSession(t *testing.T) *session {
	e := newEnv(t, generalTools(app.GeneralDeps{}))
	return &session{e: e, world: e.world}
}

// call runs name with args and keeps its result in the context.
func (s *session) call(t *testing.T, name string, args map[string]any) toolrt.Outcome {
	t.Helper()
	inv := s.e.inv(name, jsonArgs(args))
	inv.World = s.world
	inv.Files = tool.Collect(s.results)
	o := s.e.exec(t, inv)
	s.calls++
	s.results = append(s.results, tool.FileResult{CallID: string(inv.Exec), State: o.File, Notices: o.Notices})
	return o
}

// forget drops every result from the context, as a compaction does.
func (s *session) forget() { s.results = nil }

// path is name's host path in the fake world.
func (s *session) path(t *testing.T, name string) string {
	t.Helper()
	tg, err := s.e.world.FS().Resolve(testCtx(t), name)
	if err != nil {
		t.Fatal(err)
	}
	return tg.Path
}

// put writes a file behind the tools' back.
func (s *session) put(t *testing.T, name, content string) {
	t.Helper()
	p := s.path(t, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s *session) content(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(s.path(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// countingWorld counts the writes its FS sends. failAfter makes a write
// land and then report a transport error; beforeRead runs before a read.
type countingWorld struct {
	execenv.World
	mu          sync.Mutex
	writes      int
	failAfter   bool
	beforeRead  func()
	beforeWrite func()
}

func (w *countingWorld) FS() execenv.FS { return countingFS{w.World.FS(), w} }

func (w *countingWorld) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes
}

type countingFS struct {
	execenv.FS
	w *countingWorld
}

var errConnLost = errors.New("connection lost")

func (f countingFS) Read(ctx context.Context, t execenv.Target, off, max int64) ([]byte, execenv.Version, error) {
	f.w.mu.Lock()
	hook := f.w.beforeRead
	f.w.mu.Unlock()
	if hook != nil {
		hook()
	}
	return f.FS.Read(ctx, t, off, max)
}

func (f countingFS) Write(ctx context.Context, t execenv.Target, data []byte, g execenv.Guard) (execenv.Version, error) {
	f.w.mu.Lock()
	hook := f.w.beforeWrite
	f.w.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.w.mu.Lock()
	f.w.writes++
	fail := f.w.failAfter
	f.w.mu.Unlock()
	v, err := f.FS.Write(ctx, t, data, g)
	if err == nil && fail {
		return "", errConnLost
	}
	return v, err
}
