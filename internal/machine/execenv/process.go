package execenv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/machine/domain"
)

type process struct{ w *world }

func (x process) Start(ctx context.Context, key execenv.StartKey, c execenv.Cmd) error {
	if key == "" || (len(c.Argv) == 0) == (c.Script == "") {
		return fmt.Errorf("machine: start needs a key and exactly one of argv and script")
	}
	if len(c.Stdin) > execenv.MaxStdin {
		return fmt.Errorf("machine: stdin is %d bytes, over %d", len(c.Stdin), execenv.MaxStdin)
	}
	req := startReq{World: x.w.h.world(), Key: string(key), Argv: c.Argv, Script: c.Script, Shell: c.Shell,
		Dir: c.Dir, Env: c.Env, Stdin: c.Stdin, TTY: c.TTY, Keep: c.Keep}
	return x.w.call(ctx, opProcessStart, req, nil, 0)
}

func exitOf(e *exit) *execenv.Exit {
	if e == nil {
		return nil
	}
	return &execenv.Exit{Code: e.Code, Signal: e.Signal, Lost: e.Lost, Aborted: e.Aborted}
}

// Read long-polls the machine in rounds of pollWait until bytes arrive, the
// output is sealed or ctx ends.
func (x process) Read(ctx context.Context, key execenv.StartKey, off int64, max int) (execenv.Chunk, error) {
	if off < 0 || max <= 0 {
		return execenv.Chunk{}, fmt.Errorf("machine: read off %d max %d", off, max)
	}
	req := procReadReq{World: x.w.h.world(), Key: string(key), Off: off, Max: max, WaitMS: pollWait.Milliseconds()}
	for {
		var res procReadRes
		if err := x.w.call(ctx, opProcessRead, req, &res, pollWait); err != nil {
			return execenv.Chunk{}, err
		}
		if len(res.Data) > 0 || res.Exit != nil {
			return execenv.Chunk{Data: res.Data, Next: res.Next, Exit: exitOf(res.Exit)}, nil
		}
		if err := ctx.Err(); err != nil {
			return execenv.Chunk{}, err
		}
	}
}

func (x process) Wait(ctx context.Context, key execenv.StartKey) (execenv.Exit, error) {
	req := procWaitReq{World: x.w.h.world(), Key: string(key), WaitMS: pollWait.Milliseconds()}
	for {
		var res procWaitRes
		if err := x.w.call(ctx, opProcessWait, req, &res, pollWait); err != nil {
			return execenv.Exit{}, err
		}
		if res.Exit != nil {
			return *exitOf(res.Exit), nil
		}
		if err := ctx.Err(); err != nil {
			return execenv.Exit{}, err
		}
	}
}

func (x process) Kill(ctx context.Context, key execenv.StartKey, grace time.Duration) error {
	req := killReq{World: x.w.h.world(), Key: string(key), GraceMS: grace.Milliseconds()}
	return x.orDefer(ctx, key, x.w.call(ctx, opProcessKill, req, nil, grace+10*time.Second))
}

func (x process) Release(ctx context.Context, key execenv.StartKey) error {
	return x.orDefer(ctx, key, x.w.call(ctx, opProcessRelease, keyReq{World: x.w.h.world(), Key: string(key)}, nil, 0))
}

// deferTimeout bounds storing a deferred release.
const deferTimeout = 5 * time.Second

// orDefer keeps a kill or release the machine did not take (offline, or
// no answer in time) as a deferred release of key: it reaches the daemon
// at its next connection, which stops the command and frees its record. A
// refusal by the daemon is its answer and is returned as it is.
func (x process) orDefer(ctx context.Context, key execenv.StartKey, err error) error {
	if err == nil || !errors.Is(err, execenv.ErrUnavailable) && ctx.Err() == nil {
		return err
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deferTimeout)
	defer cancel()
	if derr := x.deferRelease(dctx, key); derr != nil {
		return errors.Join(err, derr)
	}
	return fmt.Errorf("%w: %w: %w", execenv.ErrDeferred, execenv.ErrUnavailable, err)
}

// deferRelease queues the release of key as a deferred machine order.
func (x process) deferRelease(ctx context.Context, key execenv.StartKey) error {
	payload, err := json.Marshal(keyReq{World: x.w.h.world(), Key: string(key)})
	if err != nil {
		return err
	}
	h := x.w.h
	op := domain.Op{Kind: domain.OpKind(opProcessRelease), Payload: payload}
	return mapErr(x.w.p.m.Defer(ctx, h.Owner, h.Machine, deferredID(h, key), op))
}

// deferredID is the one deferred release of key in a world incarnation.
func deferredID(h handle, key execenv.StartKey) domain.CallID {
	sum := sha256.Sum256([]byte(string(h.Machine) + "\x00" + h.Key + "\x00" + h.Inc + "\x00" + string(key)))
	return domain.CallID("rel" + hex.EncodeToString(sum[:16]))
}

func (x process) Write(ctx context.Context, key execenv.StartKey, data []byte) error {
	return x.w.call(ctx, opProcessInput, inputReq{World: x.w.h.world(), Key: string(key), Data: data}, nil, 0)
}

func (x process) Interrupt(ctx context.Context, key execenv.StartKey) error {
	return x.w.call(ctx, opProcessInterrupt, keyReq{World: x.w.h.world(), Key: string(key)}, nil, 0)
}

type unsupportedProcess struct{}

func (unsupportedProcess) Start(context.Context, execenv.StartKey, execenv.Cmd) error {
	return execenv.ErrUnsupported
}
func (unsupportedProcess) Read(context.Context, execenv.StartKey, int64, int) (execenv.Chunk, error) {
	return execenv.Chunk{}, execenv.ErrUnsupported
}
func (unsupportedProcess) Wait(context.Context, execenv.StartKey) (execenv.Exit, error) {
	return execenv.Exit{}, execenv.ErrUnsupported
}
func (unsupportedProcess) Kill(context.Context, execenv.StartKey, time.Duration) error {
	return execenv.ErrUnsupported
}
func (unsupportedProcess) Release(context.Context, execenv.StartKey) error {
	return execenv.ErrUnsupported
}
func (unsupportedProcess) Write(context.Context, execenv.StartKey, []byte) error {
	return execenv.ErrUnsupported
}
func (unsupportedProcess) Interrupt(context.Context, execenv.StartKey) error {
	return execenv.ErrUnsupported
}
