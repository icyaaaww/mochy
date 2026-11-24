//go:build darwin

package main

import (
	"context"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Serving's default main-thread dispatch (application.InvokeAsync when
// postMain is nil) returns without waiting for an unstarted Wails main loop.
// Kept darwin-only because linux purego application.New probes GTK4 at
// construction time and crashes on headless hosts without libgtk-4.
func TestServingDefaultPostUsesAsyncWailsDispatch(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	a := application.New(application.Options{Name: "Mochy", DisableDefaultSignalHandler: true})
	w := &windows{app: a, ctx: ctx, stop: stop}
	done := make(chan struct{})
	go func() {
		w.serving("http://127.0.0.1:1", func() string { return "" },
			func(context.Context) (int, error) { return 0, nil })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("serving waited for the main thread")
	}
}
