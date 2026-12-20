package e2b

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
)

// Stop pauses ref's E2B microVM via native POST /sandboxes/{id}/pause without
// destroying its rootfs or memory snapshot so Ensure can resume it later.
func (p *Provider) Stop(ctx context.Context, ref execenv.Ref, _ time.Duration) error {
	detail, err := p.inspectOwned(ctx, ref)
	if err != nil {
		return err
	}
	if detail.State == "paused" {
		p.dropSandboxTTYs(detail.SandboxID)
		return nil
	}
	if err := p.pauseSandbox(ctx, detail.SandboxID); err != nil {
		return err
	}
	p.dropSandboxTTYs(detail.SandboxID)
	p.dropCachedConn(detail.SandboxID)
	return nil
}

func (p *Provider) dropSandboxTTYs(sid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, t := range p.ttys {
		if k.sid == sid {
			t.close()
			delete(p.ttys, k)
		}
	}
}

// DeferRelease releases key immediately if ref's sandbox is running, or queues
// it in memory bound to ref's sandbox ID without waking a paused sandbox.
// Stale entries are dropped automatically on Destroy.
func (p *Provider) DeferRelease(ctx context.Context, ref execenv.Ref, key execenv.StartKey) error {
	if key == "" {
		return nil
	}
	detail, err := p.inspectOwned(ctx, ref)
	if errors.Is(err, execenv.ErrNotFound) {
		return nil
	}
	if err != nil {
		if errors.Is(err, execenv.ErrUnavailable) && ref.Provider == p.id && ref.Handle != "" {
			p.recordDeferred(ref.Handle, key)
			return nil
		}
		return err
	}
	if detail.State == "running" {
		conn := p.cacheFromDetail(detail)
		w := &world{p: p, id: detail.SandboxID, ref: execenv.Ref{Provider: p.id, Handle: detail.SandboxID}}
		if rerr := w.Process().Release(ctx, key); rerr != nil {
			if errors.Is(rerr, execenv.ErrNotFound) {
				return nil
			}
			p.recordDeferred(conn.sandboxID, key)
		}
		return nil
	}
	p.recordDeferred(detail.SandboxID, key)
	return nil
}

func (p *Provider) recordDeferred(sid string, key execenv.StartKey) {
	p.deferredMu.Lock()
	defer p.deferredMu.Unlock()
	set := p.deferred[sid]
	if set == nil {
		set = map[execenv.StartKey]struct{}{}
		p.deferred[sid] = set
	}
	set[key] = struct{}{}
}

func (p *Provider) takeDeferred(sid string) []execenv.StartKey {
	p.deferredMu.Lock()
	defer p.deferredMu.Unlock()
	set := p.deferred[sid]
	if len(set) == 0 {
		return nil
	}
	keys := make([]execenv.StartKey, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	delete(p.deferred, sid)
	return keys
}

func (p *Provider) flushDeferred(ctx context.Context, conn sandboxConn) {
	for _, key := range p.takeDeferred(conn.sandboxID) {
		if _, err := p.sh(ctx, conn, releaseScript, nil, rec(key)); err != nil && !errors.Is(err, execenv.ErrNotFound) {
			p.log.WarnContext(ctx, "e2b: flush deferred release", "sandbox", conn.sandboxID, "key", key, "err", err)
		}
	}
}
