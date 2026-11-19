//go:build unix

package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
)

const (
	lockFile    = "instance.lock"
	controlFile = "control.sock"
	// dialRetry paces Ask while the lock holder has not bound the socket yet.
	dialRetry = 50 * time.Millisecond
)

var (
	_ app.InstanceLock   = (*Dir)(nil)
	_ app.ControlChannel = (*Dir)(nil)
)

type ack struct {
	OK bool `json:"ok"`
}

// Listen serves control.sock until ctx ends. Only the instance lock holder
// calls it, so a socket file left by a crashed holder is removed first.
func (d *Dir) Listen(ctx context.Context, serve func(app.OpenWindow) error) error {
	p := filepath.Join(d.path, controlFile)
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("statedir: %w", err)
	}
	l, err := net.Listen("unix", p)
	if err != nil {
		return fmt.Errorf("statedir: control: %w", err)
	}
	defer l.Close() // also unlinks the socket file
	if err := os.Chmod(p, 0o600); err != nil {
		return fmt.Errorf("statedir: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("statedir: control: %w", err)
		}
		go handle(ctx, c, serve)
	}
}

// handle reads one request and acknowledges it once serve accepts it.
func handle(ctx context.Context, c net.Conn, serve func(app.OpenWindow) error) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, app.ControlTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	var req app.OpenWindow
	if err := json.NewDecoder(c).Decode(&req); err != nil {
		return
	}
	if serve(req) != nil {
		return
	}
	_ = json.NewEncoder(c).Encode(ack{OK: true})
}

// Ask sends req over control.sock and waits for the acknowledgement until
// ctx ends. It redials while the socket is not bound yet: the holder takes
// the lock before it starts listening.
func (d *Dir) Ask(ctx context.Context, req app.OpenWindow) error {
	c, err := d.dial(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", app.ErrNotResponding, err)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	var a ack
	err = json.NewEncoder(c).Encode(req)
	if err == nil {
		err = json.NewDecoder(c).Decode(&a)
	}
	if err != nil || !a.OK {
		return fmt.Errorf("%w: no acknowledgement", app.ErrNotResponding)
	}
	return nil
}

func (d *Dir) dial(ctx context.Context) (net.Conn, error) {
	var dl net.Dialer
	p := filepath.Join(d.path, controlFile)
	for {
		c, err := dl.DialContext(ctx, "unix", p)
		if err == nil {
			return c, nil
		}
		t := time.NewTimer(dialRetry)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, err
		case <-t.C:
		}
	}
}
