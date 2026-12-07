package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
)

// writeInput writes the run's input into the branch history, before its
// first boundary: its own message, then on an existing
// branch every item that waited for a new run, in Seq order, which a
// wake run is admitted for. The append goes under the branch's writer
// key, taken and released in this Tx, so no zombie attempt of the last
// run interleaves with it. A held key is ErrBranchHeld; a continue with
// no message then leaves its waiting items for its round boundaries.
func (s Stores) writeInput(ctx context.Context, l *actapp.Listing, p AdmissionPlan) error {
	if p.Run != nil && p.Run.Kind == domain.KindCompact {
		return nil
	}
	if p.Message == nil && p.Target.Kind != domain.TargetExisting {
		return nil
	}
	err := s.underWriterKey(ctx, l.Tx(), p.Branch, func(lease kernel.LeaseRef) error {
		nodes, err := s.inputNodes(ctx, l, p)
		if err != nil || len(nodes) == 0 {
			return err
		}
		_, err = s.Loop().AppendAtHead(ctx, l, p.Branch, lease, nodes)
		return err
	})
	if errors.Is(err, ErrBranchHeld) && p.Message == nil && p.Run.Kind != domain.KindWake {
		return nil
	}
	return err
}

// underWriterKey runs fn under b's writer key, Held and Acquired in tx and
// released in it (VoidTx's way).
func (s Stores) underWriterKey(ctx context.Context, tx store.Tx, b kernel.BranchID, fn func(kernel.LeaseRef) error) error {
	key := kernel.WriterKey(b)
	_, done := s.Process.Hold(ctx, key)
	// Released in this Tx or never taken: a rollback leaves nothing for the
	// Hold to protect.
	defer done()
	lease, err := s.Leases.Acquire(tx, key)
	if errors.Is(err, store.ErrLeaseHeld) {
		return fmt.Errorf("%w: %w", ErrBranchHeld, err)
	}
	if err != nil {
		return err
	}
	if err := fn(lease); err != nil {
		return err
	}
	return s.Leases.Release(tx, lease)
}

// inputNodes are the run's own message, then the items its admission
// claims on an existing branch, as their user nodes.
func (s Stores) inputNodes(ctx context.Context, l *actapp.Listing, p AdmissionPlan) ([]wire.Node, error) {
	r := *p.Run
	var nodes []wire.Node
	if d := p.Delegate; d != nil && d.Context {
		n, err := s.subagentContext(ctx, l, p)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	if p.Message != nil {
		c, err := content(p.Message)
		if err != nil {
			return nil, err
		}
		id := loop.InputNodeID(inboxdomain.ItemIDFor(r.Owner, inboxdomain.IdempotencyKey(p.Key)))
		n, err := loop.OwnNode(id, r.ID, c.Text, c)
		if err != nil {
			return nil, err
		}
		if p.PureImage {
			n.Display = markPureImageDisplay(n.Display)
		}
		nodes = append(nodes, n)
	}
	if p.Target.Kind != domain.TargetExisting {
		return nodes, nil
	}
	var items []inboxdomain.Item
	var err error
	isolated := p.Isolated || p.PureImage
	if isolated {
		if p.Message != nil || r.Kind != domain.KindWake {
			return nodes, nil
		}
		if p.WakeHead != "" {
			items, err = inboxapp.ClaimItemIn(ctx, s.inbox(l), p.Branch, r.ID, p.WakeHead, p.WakeSeq)
		} else {
			items, err = inboxapp.ClaimAdmissionIn(ctx, s.inbox(l), p.Branch, r.ID, 1, false)
		}
	} else {
		items, err = inboxapp.ClaimAdmissionIn(ctx, s.inbox(l), p.Branch, r.ID, 0, true)
	}
	if err != nil {
		return nil, err
	}
	if r.Kind == domain.KindWake {
		if len(items) == 0 {
			if isolated {
				return nil, errWakeHeadChanged
			}
			return nil, errWakeNothingClaimed
		}
		if isolated && items[0].Kind() != inboxdomain.Turn {
			return nil, errWakeHeadChanged
		}
		if p.WakeHead != "" && (items[0].ID() != p.WakeHead || items[0].Seq() != p.WakeSeq) {
			return nil, errWakeHeadChanged
		}
		if !bytes.Equal(earliestTurnConfig(items), p.WakeConfig) {
			return nil, errWakeHeadChanged
		}
	}
	if len(items) == 0 {
		return nodes, nil
	}
	cfg, err := agentapp.DecodeRunConfig(r.Config.Body)
	if err != nil {
		return nil, err
	}
	var ages map[string]int
	if loop.HasMonitorTask(items) {
		tail, err := convapp.RecentSegmentNodes(ctx, s.Conversation.Bind(l.Tx(), nil).Branches(), p.Branch, ldomain.MonitorFullRefreshNodes)
		if err != nil {
			return nil, err
		}
		ages = ldomain.MonitorTaskAgeFromNodes(tail)
		if len(nodes) > 0 {
			for id := range ages {
				ages[id] += len(nodes)
			}
		}
	}
	delivered, err := loop.DeliveredNodes(r.ID, string(cfg.Model), items, ages)
	for i := range delivered {
		at := r.AdmittedAt.UnixMilli()
		delivered[i].Timing.Body = wire.ContentSpan{Start: at, End: at}
		if p.PureImage && delivered[i].Role == wire.RoleUser && !wire.IsNotice(delivered[i].Display) {
			delivered[i].Display = markPureImageDisplay(delivered[i].Display)
		}
	}
	return append(nodes, delivered...), err
}

func markPureImageDisplay(existing json.RawMessage) json.RawMessage {
	if len(existing) == 0 {
		return json.RawMessage(`{"pure_image":true}`)
	}
	var m map[string]any
	if err := json.Unmarshal(existing, &m); err != nil || m == nil {
		return json.RawMessage(`{"pure_image":true}`)
	}
	m["pure_image"] = true
	raw, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{"pure_image":true}`)
	}
	return raw
}

func earliestTurnConfig(items []inboxdomain.Item) []byte {
	for _, it := range items {
		if it.Kind() == inboxdomain.Turn && len(it.Config()) > 0 {
			return it.Config()
		}
	}
	return nil
}

// subagentContext is the hidden note a new sub-agent's history starts
// with, before its prompt: an injection of no run, so every run of the
// branch shows it to the model and the transcript never does (old
// subagentContextMessage, kept as a hidden history message).
func (s Stores) subagentContext(ctx context.Context, l *actapp.Listing, p AdmissionPlan) (wire.Node, error) {
	d := p.Delegate
	env, err := s.focusOf(ctx, l.Tx(), d.ParentBranch)
	if err != nil {
		return wire.Node{}, err
	}
	id := loop.InputNodeID(inboxdomain.ItemIDFor(p.Run.Owner, inboxdomain.IdempotencyKey(p.Key+":context")))
	text := ldomain.SubagentContext(d.ParentTree, d.ParentBranch, env, d.Fork)
	return loop.ContextNode(id, text), nil
}

// focusOf is the environment b works in, as query_environments names it: a
// machine's id or a sandbox world's short id; "" before it has one.
func (s Stores) focusOf(ctx context.Context, tx store.Tx, b kernel.BranchID) (string, error) {
	e, _, err := s.Env(tx).Branches.Get(ctx, b)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", nil
	case err != nil:
		return "", err
	}
	f := e.Focus()
	if f.Machine != "" {
		return string(f.Machine), nil
	}
	if f.OnSandbox() {
		return envapp.ShortID(f.Sandbox.Handle), nil
	}
	return "", nil
}
