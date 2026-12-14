package app

import (
	"fmt"
	"log/slog"
	"runtime/debug"

	"golang.org/x/sync/errgroup"
)

// recovered runs fn and turns a panic in it into an error, logged once
// with its stack. Every goroutine a tool starts to run world or file-space
// code goes through it: that code is not ours, and a panic on a goroutine
// nobody recovers ends the whole process.
func recovered(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("tools: goroutine panic", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn()
}

// safeGo runs fn on g through recovered, so a panic fails the group, and
// cancels its context, instead of the process.
func safeGo(g *errgroup.Group, fn func() error) {
	g.Go(func() error { return recovered(fn) })
}
