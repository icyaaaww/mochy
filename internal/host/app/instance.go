package app

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

var (
	// ErrInstanceLocked: another process holds the instance lock.
	ErrInstanceLocked = errors.New("host: instance locked")
	// ErrHandedOff: the running instance acknowledged the open-window
	// request; this process should exit 0 without loading anything.
	ErrHandedOff = errors.New("host: handed off to the running instance")
	// ErrNotResponding: the instance lock is held but its control channel
	// did not acknowledge in time.
	ErrNotResponding = errors.New("host: running instance not responding")
)

// ControlTimeout bounds how long a second launch waits for the running
// instance to acknowledge (D-r2-11).
const ControlTimeout = 3 * time.Second

// OpenWindow asks the running desktop instance for a new window. Args are
// the second launch's start arguments, passed to the shell unparsed.
type OpenWindow struct {
	Args []string `json:"args"`
}

// InstanceLock is the desktop process lock in the state directory.
type InstanceLock interface {
	// TryLock does not wait; a held lock returns ErrInstanceLocked.
	TryLock() (release func(), err error)
}

// ControlChannel is the local control channel in the state directory.
type ControlChannel interface {
	// Listen serves requests until ctx ends, acknowledging each one after
	// serve returns nil.
	Listen(ctx context.Context, serve func(OpenWindow) error) error
	// Ask sends req and waits for the acknowledgement until ctx ends; no
	// listener or no acknowledgement returns ErrNotResponding.
	Ask(ctx context.Context, req OpenWindow) error
}

// Instance is this process's claim on the desktop state directory.
type Instance struct {
	ch      ControlChannel
	release func()
}

// ClaimInstance is the first step of a desktop launch, before the store is
// opened: it takes the instance lock, or hands args to the process holding
// it and returns ErrHandedOff, or returns ErrNotResponding. It never takes
// the lock from a process that does not answer.
func ClaimInstance(ctx context.Context, lock InstanceLock, ch ControlChannel, args []string) (*Instance, error) {
	release, err := lock.TryLock()
	if err == nil {
		return &Instance{ch: ch, release: release}, nil
	}
	if !errors.Is(err, ErrInstanceLocked) {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ctx, ControlTimeout)
	defer cancel()
	if err := ch.Ask(actx, OpenWindow{Args: args}); err != nil {
		return nil, err
	}
	return nil, ErrHandedOff
}

// ServeControl serves the control channel until ctx ends, handing every
// open-window request to open. The desktop shell will subscribe here; until
// it exists, LogOpenWindow records the request.
func (in *Instance) ServeControl(ctx context.Context, open func(OpenWindow) error) error {
	return in.ch.Listen(ctx, open)
}

// Release drops the instance lock; call it after the store is closed.
func (in *Instance) Release() { in.release() }

// LogOpenWindow is the open-window handler until the shell exists.
func LogOpenWindow(log *slog.Logger) func(OpenWindow) error {
	return func(req OpenWindow) error {
		log.Info("desktop: open window requested", "args", req.Args)
		return nil
	}
}
