package execenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// call runs one op on the world's machine and decodes its result into out.
// wait is how long the op itself may block on the machine; the call's
// deadline adds the provider's timeout to it. Every call gets a fresh ID:
// the machine dedupes the side effects themselves (world key, StartKey),
// and a derived ID would attach a later call to an earlier, ended one.
// A call the connection did not take is sent again once: nothing ran, and
// the pause lets the holder notice the drop, so the second call waits for
// the daemon's reconnect instead of racing the dead connection.
func (p *Provider) call(ctx context.Context, h handle, kind string, req, out any, wait time.Duration) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return p.callJSON(ctx, h, kind, payload, out, wait)
}

// callJSON sends a pre-encoded op payload and decodes the standard JSON Reply.
func (p *Provider) callJSON(ctx context.Context, h handle, kind string, payload []byte, out any, wait time.Duration) error {
	body, err := p.invokeRaw(ctx, h, kind, payload, wait)
	if err != nil {
		return err
	}
	var r reply
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("machine: %s reply: %w", kind, err)
	}
	if r.Err != nil {
		return replyError(kind, r.Err)
	}
	if out == nil || len(r.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return fmt.Errorf("machine: %s result: %w", kind, err)
	}
	return nil
}

// invokeRaw sends a pre-encoded op payload, retrying once on ErrConnClosed,
// and returns the raw completed response body.
func (p *Provider) invokeRaw(ctx context.Context, h handle, kind string, payload []byte, wait time.Duration) ([]byte, error) {
	var (
		body []byte
		err  error
	)
	for retried := false; ; {
		body, err = p.collect(ctx, app.InvokeRequest{
			Owner: h.Owner, Machine: h.Machine, CallID: kernel.NewID[domain.CallID]("ee"),
			Op:       domain.Op{Kind: domain.OpKind(kind), Payload: payload},
			Deadline: p.clock.Now().Add(wait + p.timeout),
		})
		// Stream reads and writes advance the socket and cannot be replayed.
		if domain.OpKind(kind) == domain.OpPreview || retried || !errors.Is(err, app.ErrConnClosed) || ctx.Err() != nil {
			break
		}
		retried = true
		if !pause(ctx, domain.UnsentRetry) {
			break
		}
	}
	return body, err
}

// pause waits d, false when ctx ends first.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// collect gathers the body until End; a ctx that ends first wins, so a
// cancelled long poll returns ctx.Err() at once.
func (p *Provider) collect(ctx context.Context, req app.InvokeRequest) ([]byte, error) {
	var body []byte
	for ch, err := range p.m.Invoke(ctx, req) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, mapErr(err)
		}
		body = append(body, ch.Data...)
		if ch.End != nil {
			return body, outcomeErr(req.Op.Kind, *ch.End)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, fmt.Errorf("%w: %s ended without an outcome", execenv.ErrUnavailable, req.Op.Kind)
}

// outcomeErr: only Completed carries a reply. A call that could not finish
// (offline, timed out, lost with its holder) is retryable; an offline
// failure also marks ErrOffline because the call was never dispatched. A
// revoked machine is gone for good.
func outcomeErr(kind domain.OpKind, o domain.Outcome) error {
	switch {
	case o.Kind == domain.OutcomeCompleted:
		return nil
	case o.Kind == domain.OutcomeFailed && o.Failure == domain.FailureRevoked:
		return fmt.Errorf("%w: machine revoked", execenv.ErrNotFound)
	case o.Kind == domain.OutcomeFailed && o.Failure == domain.FailureOffline:
		return fmt.Errorf("%w: %w: %s machine offline", execenv.ErrOffline, execenv.ErrUnavailable, kind)
	case o.Kind == domain.OutcomeFailed && o.Failure == domain.FailureOp:
		return fmt.Errorf("machine: %s failed: %s", kind, o.Detail)
	}
	return fmt.Errorf("%w: %s ended with outcome %d", execenv.ErrUnavailable, kind, o.Kind)
}

// mapErr maps the machine context's errors onto the execenv vocabulary.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotOwner), errors.Is(err, domain.ErrMachineRevoked), errors.Is(err, app.ErrNotFound):
		return fmt.Errorf("%w: %w", execenv.ErrNotFound, err)
	case errors.Is(err, domain.ErrMachineOffline):
		return fmt.Errorf("%w: %w: %w", execenv.ErrOffline, execenv.ErrUnavailable, err)
	case errors.Is(err, domain.ErrStaleEpoch),
		errors.Is(err, app.ErrConnClosed), errors.Is(err, app.ErrLeaseLost):
		return fmt.Errorf("%w: %w", execenv.ErrUnavailable, err)
	case errors.Is(err, domain.ErrCapabilityMissing):
		return fmt.Errorf("%w: %w", execenv.ErrUnsupported, err)
	}
	return err
}

func replyError(kind string, e *replyErr) error {
	var base error
	switch e.Code {
	case codeWorldGone, codeNoKey:
		base = execenv.ErrNotFound
	case codeNotExist:
		base = fs.ErrNotExist
	case codeConflict:
		base = execenv.ErrVersionConflict
	case codeUnavailable:
		base = execenv.ErrUnavailable
	case codeNoStdin:
		base = execenv.ErrStdinClosed
	case codeSearch:
		return errors.New(e.Msg) // the search's own reason, shown alone
	default:
		return fmt.Errorf("machine: %s refused: %s: %s", kind, e.Code, e.Msg)
	}
	return fmt.Errorf("%w: %s: %s", base, kind, e.Msg)
}
