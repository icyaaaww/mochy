//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
)

// shortDir keeps control.sock under the unix socket path limit, which a
// nested t.TempDir() on macOS can exceed.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mdt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// A second launch hands its arguments to the running instance and returns
// ErrHandedOff; the running instance gets the open-window request.
func TestSecondLaunchOpensWindowInFirst(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opened := make(chan app.OpenWindow, 1)
	done := make(chan error, 1)
	cfg := servingConfig(t, dir)
	go func() {
		done <- run(ctx, cfg, nil, func(w app.OpenWindow) error { opened <- w; return nil })
	}()
	waitServing(t, cfg.Listen, done)

	args := []string{"--state-dir", dir, "mochy://chat/1"}
	if err := run(t.Context(), testConfig(dir), args, ignoreOpen); !errors.Is(err, app.ErrHandedOff) {
		t.Fatalf("second run: %v, want ErrHandedOff", err)
	}
	select {
	case w := <-opened:
		if !slices.Equal(w.Args, args) {
			t.Errorf("open window args = %q, want %q", w.Args, args)
		}
	default:
		t.Fatal("first instance got no open-window request before the acknowledgement")
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("first run: %v", err)
	}
}

// When the lock holder does not answer, a second launch reports it within
// the control timeout, loads nothing and never takes the lock.
func TestSecondLaunchNotResponding(t *testing.T) {
	dir := shortDir(t)
	sd, err := hostdata.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	release, err := sd.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	start := time.Now()
	err = run(t.Context(), testConfig(dir), nil, ignoreOpen)
	if !errors.Is(err, app.ErrNotResponding) {
		t.Fatalf("run: %v, want ErrNotResponding", err)
	}
	if d := time.Since(start); d > app.ControlTimeout+time.Second {
		t.Errorf("run took %v, want about %v", d, app.ControlTimeout)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "instance.lock" {
			t.Errorf("state dir holds %s; a second launch must load nothing", e.Name())
		}
	}
	if _, err := sd.TryLock(); !errors.Is(err, app.ErrInstanceLocked) {
		t.Errorf("TryLock after the second launch: %v, want the first holder to keep it", err)
	}
}
