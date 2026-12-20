//go:build darwin || linux || windows

package hostexec

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// rawBody returned from a handler is sent directly as the call body without
// wrapping in Reply. Refusals still return *Error and encode as Reply{Err}.
type rawBody []byte

// handler runs one op on its decoded request. An *Error result is the
// op's refusal; context errors end the call TimedOut or Cancelled; any other
// error fails the call.
type handler func(e *Executor, ctx context.Context, payload []byte) (any, error)

var handlers = map[string]handler{
	"preview.loopback": decode(func(e *Executor, ctx context.Context, r proto.PreviewRequest) (any, error) { return e.preview(ctx, r) }),
	OpWorldEnsure:      decode(func(e *Executor, _ context.Context, r EnsureReq) (any, error) { return e.ensure(r) }),
	OpWorldDestroy:     decode(func(e *Executor, _ context.Context, r DestroyReq) (any, error) { return nil, e.destroy(r.World) }),
	OpFSResolve:        decode(func(e *Executor, _ context.Context, r PathReq) (any, error) { return e.resolve(r) }),
	OpFSStat:           decode(func(e *Executor, ctx context.Context, r PathReq) (any, error) { return e.stat(ctx, r) }),
	OpFSRead:           decode(func(e *Executor, ctx context.Context, r FSReadReq) (any, error) { return e.readFile(ctx, r) }),
	OpFSWrite:          decode(func(e *Executor, ctx context.Context, r FSWriteReq) (any, error) { return e.writeFile(ctx, r) }),
	OpFSRemove:         decode(func(e *Executor, ctx context.Context, r FSRemoveReq) (any, error) { return nil, e.removeFile(ctx, r) }),
	OpFSRename:         decode(func(e *Executor, ctx context.Context, r FSRenameReq) (any, error) { return nil, e.renameFile(ctx, r) }),
	OpFSReadDir:        decode(func(e *Executor, _ context.Context, r PathReq) (any, error) { return e.readDir(r) }),
	OpFSWalk:           decode(func(e *Executor, ctx context.Context, r WalkReq) (any, error) { return e.walk(ctx, r) }),
	OpFSPut:            func(e *Executor, ctx context.Context, p []byte) (any, error) { return nil, e.putFiles(ctx, p) },
	OpFSGet:            decode(func(e *Executor, ctx context.Context, r FSGetReq) (any, error) { return e.getFiles(ctx, r) }),
	OpFSGrep:           decode(func(e *Executor, ctx context.Context, r GrepReq) (any, error) { return e.grep(ctx, r) }),
	OpExecRun:          decode(func(e *Executor, ctx context.Context, r ExecReq) (any, error) { return e.execRun(ctx, r) }),
	OpProcessStart:     decode(func(e *Executor, _ context.Context, r StartReq) (any, error) { return nil, e.start(r) }),
	OpProcessRead:      decode(func(e *Executor, ctx context.Context, r ProcReadReq) (any, error) { return e.read(ctx, r) }),
	OpProcessWait:      decode(func(e *Executor, ctx context.Context, r ProcWaitReq) (any, error) { return e.wait(ctx, r) }),
	OpProcessKill:      decode(func(e *Executor, ctx context.Context, r KillReq) (any, error) { return nil, e.kill(ctx, r) }),
	OpProcessRelease:   decode(func(e *Executor, _ context.Context, r KeyReq) (any, error) { return nil, e.release(r) }),
	OpProcessInput:     decode(func(e *Executor, _ context.Context, r InputReq) (any, error) { return nil, e.input(r) }),
	OpProcessResize:    decode(func(e *Executor, _ context.Context, r ResizeReq) (any, error) { return nil, e.resize(r) }),
	OpProcessInterrupt: decode(func(e *Executor, _ context.Context, r KeyReq) (any, error) { return nil, e.interrupt(r) }),
}

func decode[R any](fn func(*Executor, context.Context, R) (any, error)) handler {
	return func(e *Executor, ctx context.Context, payload []byte) (any, error) {
		var r R
		if err := json.Unmarshal(payload, &r); err != nil {
			return nil, fmt.Errorf("hostexec: payload: %w", err)
		}
		return fn(e, ctx, r)
	}
}

// dispatch runs the op and encodes its result. When a handler returns a
// rawBody, isRaw is true and body holds the raw response bytes directly.
func (e *Executor) dispatch(ctx context.Context, kind string, payload []byte) (body []byte, isRaw bool, err error) {
	h, ok := handlers[kind]
	if !ok {
		return nil, false, fmt.Errorf("hostexec: unknown op %q", kind)
	}
	res, err := h(e, ctx, payload)
	if err != nil || res == nil {
		return nil, false, err
	}
	if raw, ok := res.(rawBody); ok {
		return []byte(raw), true, nil
	}
	b, err := json.Marshal(res)
	return b, false, err
}

func refuse(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}
