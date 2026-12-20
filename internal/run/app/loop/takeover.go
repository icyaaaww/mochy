package loop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// stopTimeout bounds the last writes of a stopped or handed-off attempt
// on a detached ctx.
const stopTimeout = 10 * time.Second

// errImageAlreadyBilled stops a taken-over image-output run whose earlier
// attempt got, or may have got, a reply that never committed: sending the
// request again could bill the images twice.
var errImageAlreadyBilled = errors.New("image generation request was already sent in an earlier attempt; please verify results before retrying")

// checkImageTakeover lets an image-output run call upstream again only when
// every request of its own that may have reached upstream is a committed
// round. A request still open, interrupted or completed may have been
// billed; one that failed or was cancelled got no reply, and the model
// retries those itself. A failover or a round that already committed is
// therefore no reason to stop.
func (a *attempt) checkImageTakeover(ctx context.Context) error {
	if !a.outputsImage() || a.d.p.Usage == nil {
		return nil
	}
	if a.view.LastRole == wire.RoleAssistant && a.view.LastRun == a.spec.Run {
		return nil
	}
	c, err := a.d.p.Usage.Requests(ctx, a.spec.Owner, a.spec.Run, PurposeRun)
	if err != nil {
		return fmt.Errorf("read run requests: %w", err)
	}
	if c.Open+c.Interrupted+c.Completed > int64(a.view.Committed) {
		return errImageAlreadyBilled
	}
	return nil
}

// takeover settles the calls an earlier gen left open (D-al-6): results
// for settled, denied and interrupted calls are written here; calls to run
// again stay open for the first boundary to dispatch. The calls of a round
// cut short are never dispatched: the first boundary ends the run, whose
// end closes them.
func (a *attempt) takeover(ctx context.Context) error {
	if len(a.view.Open) == 0 || a.view.CutShort() {
		return nil
	}
	settled, adopted, priorEnvDenied, err := a.settlements(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	acts := domain.PlanTakeover(a.view, func(c domain.OpenCall) domain.ToolTraits { return a.traits(a.calls[c.Key]) }, a.openCallNeedsWorld, settled, adopted, priorEnvDenied)
	var interrupted []ExecStart
	for _, act := range acts {
		c := a.calls[act.Key]
		t := a.traits(c)
		switch act.Kind {
		case domain.ActInterrupted:
			if adopted[act.Key] && t.Defers == "" {
				interrupted = append(interrupted, ExecStart{Key: act.Key, Exec: a.exec(act.Key), Name: c.Name, Call: c.WireID})
			}
		case domain.ActRedispatch:
			if act.Settle.Child != "" || len(act.Settle.Display) > 0 {
				a.resumed[act.Key] = act.Settle
			}
			if (t.Defers == tool.DeferDelegation || t.Defers == tool.DeferSessionMessage) && adopted[act.Key] {
				// Child execution already exists and is still running: park and
				// wait for its result instead of re-dispatching into runCall
				// (which would return TextToolDisabled if the tool was disabled).
				a.dispatched[act.Key] = true
			}
			if t.Defers == "" && adopted[act.Key] {
				a.preAdopted[act.Key] = true
			}
		}
	}
	err = a.adopt(ctx, interrupted)
	var rs []ResultWrite
	for _, act := range acts {
		if text, isErr, ok := domain.ResultOf(act); ok {
			rs = append(rs, a.settledWrite(act, text, isErr))
		}
	}
	a.mu.Unlock()
	if err != nil || len(rs) == 0 {
		return err
	}
	return a.record(ctx, rs...)
}

// settlements reads the persisted settlements of the open calls: answers from
// the inbox (including already-closed failed Environment calls earlier in
// the same turn so upgrade takeovers honor committed denials), results of
// delegated child executions, and existence of execution rows for unsettled
// open calls.
func (a *attempt) settlements(ctx context.Context) (map[domain.CallKey]domain.Settlement, map[domain.CallKey]bool, map[domain.CallKey]bool, error) {
	keys := make([]domain.CallKey, 0, len(a.view.Open))
	openNodes := map[kernel.NodeID]int{}
	for _, c := range a.view.Open {
		keys = append(keys, c.Key)
		if c.Key.Ordinal > openNodes[c.Key.Node] {
			openNodes[c.Key.Node] = c.Key.Ordinal
		}
	}
	var closedEnvKeys []domain.CallKey
	for node, maxOrd := range openNodes {
		for i := range maxOrd {
			pk := domain.CallKey{Node: node, Ordinal: i}
			if _, open := a.view.OpenCall(pk); open {
				continue
			}
			c, ok := a.calls[pk]
			if !ok || !toolsdomain.ChangesEnvironment(c.Name, c.Args) {
				continue
			}
			if rn, found := a.resultNodeByWire(c.WireID); found {
				if res, ok := rn.Result(); ok && res.Status != wire.ToolOK {
					closedEnvKeys = append(closedEnvKeys, pk)
					keys = append(keys, pk)
				}
			}
		}
	}
	answers, err := a.d.p.Settlements.Answers(ctx, a.spec.Run, keys)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read answers: %w", err)
	}
	out := make(map[domain.CallKey]domain.Settlement, len(answers))
	for _, s := range answers {
		out[s.Key] = s
	}
	var priorEnvDenied map[domain.CallKey]bool
	if len(closedEnvKeys) > 0 {
		priorEnvDenied = map[domain.CallKey]bool{}
		for _, c := range a.view.Open {
			denied := false
			for i := range c.Key.Ordinal {
				pk := domain.CallKey{Node: c.Key.Node, Ordinal: i}
				if _, open := a.view.OpenCall(pk); open {
					continue
				}
				pc, ok := a.calls[pk]
				if !ok || !toolsdomain.ChangesEnvironment(pc.Name, pc.Args) {
					continue
				}
				if rn, found := a.resultNodeByWire(pc.WireID); found {
					if res, ok := rn.Result(); ok && res.Status == wire.ToolOK {
						denied = false
						continue
					}
				}
				if s, ok := out[pk]; ok && s.Kind != "" && domain.PlanResume(s).Kind == domain.ActDenied {
					denied = true
				}
			}
			if denied {
				priorEnvDenied[c.Key] = true
			}
		}
	}
	adopted := make(map[domain.CallKey]bool, len(a.view.Open))
	for _, c := range a.view.Open {
		kind := a.traits(a.calls[c.Key]).Defers
		if kind == tool.DeferDelegation || kind == tool.DeferSessionMessage {
			s, exists, err := a.d.p.Settlements.ReadResult(ctx, a.exec(c.Key), kind)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("read %s result: %w", c.Name, err)
			}
			if exists {
				adopted[c.Key] = true
			}
			if s.Kind == domain.SettleMoved {
				exec := a.exec(c.Key)
				how := toolsdomain.Moved
				switch {
				case toolsdomain.AsksBackground(a.calls[c.Key].Args):
					how = toolsdomain.Started
				case slices.Contains(a.spec.AutoBackground, exec):
					how = toolsdomain.AutoMoved
				}
				s.Payload = toolsdomain.Receipt(how, exec, a.spec.Config.FgWindow)
				s.Display = backgroundDisplay(nil, exec)
			}
			if s.Kind != "" {
				s.Key = c.Key
				out[c.Key] = s
			}
			continue
		}
		if kind == "" && out[c.Key].Kind == "" {
			ok, err := a.d.p.Settlements.HasExec(ctx, a.exec(c.Key))
			if err != nil {
				return nil, nil, nil, fmt.Errorf("check %s exec: %w", c.Name, err)
			}
			if ok {
				adopted[c.Key] = true
			}
		}
	}
	return out, adopted, priorEnvDenied, nil
}

// stop closes a stopped attempt (D-al-5): what a cut round showed is
// committed incomplete, and every open call, parked ones included, is closed as
// cancelled. It runs on a detached ctx so the stop itself cannot cut it.
func (a *attempt) stop(ctx context.Context) (DriveResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	if err := a.closeAll(ctx); err != nil {
		if errors.Is(err, ErrFenced) {
			return a.result(LeaseLost, domain.AttemptOutcome{}), nil
		}
		if errors.Is(err, ErrBranchDeleted) {
			return a.deleted(), nil
		}
		return DriveResult{}, err
	}
	return a.result(Stopped, domain.AttemptOutcome{Kind: domain.OutcomeCancelled, Stop: domain.StopCancelled}), nil
}

func (a *attempt) closeAll(ctx context.Context) error {
	a.mu.Lock()
	if err := a.commitPartial(ctx, domain.StopCancelled); err != nil && !errors.Is(err, execdomain.ErrStopped) {
		a.mu.Unlock()
		return err
	}
	a.round = nil
	keys := make([]domain.CallKey, len(a.view.Open))
	for i, c := range a.view.Open {
		keys[i] = c.Key
	}
	var unheld []ExecStart
	for _, k := range keys {
		c := a.calls[k]
		exec := a.exec(k)
		if _, ok := a.execLeases[exec]; ok {
			continue
		}
		_, active := a.activeTraits[c.Name]
		if (active || a.preAdopted[k]) && a.traits(c).Defers == "" {
			unheld = append(unheld, ExecStart{Key: k, Exec: exec, Name: c.Name, Call: c.WireID})
		}
	}
	if err := a.adopt(ctx, unheld); err != nil {
		a.mu.Unlock()
		return err
	}
	if err := a.settledApprovals(ctx, keys); err != nil {
		a.mu.Unlock()
		return err
	}
	var rs []ResultWrite
	for _, act := range domain.CloseOnCancel(a.view) {
		text, isErr, _ := domain.ResultOf(act)
		question := a.traits(a.calls[act.Key]).Defers == tool.DeferQuestion
		if question {
			text, isErr = domain.TextQuestionStopped, false
		}
		w := a.resultWrite(act.Key, text, isErr, nil)
		w.Cancelled = true
		if question {
			w.Effect = EffectSettleCancelled
			qID := inboxdomain.QuestionIDFor(a.spec.Run, domain.CallID(act.Key))
			w.Node.Display, w.Status = closedQuestion(string(qID), w.WireID)
		}
		rs = append(rs, w)
	}
	a.mu.Unlock()
	if len(rs) == 0 {
		return nil
	}
	return a.record(ctx, rs...)
}

// settledApprovals records in resumed the approvals of keys the user
// already answered that no takeover read: a stop that comes before the
// granted call runs again still ends its card (old QuestionResultMessage
// for an approval that never resumed its tool). Caller holds mu.
func (a *attempt) settledApprovals(ctx context.Context, keys []domain.CallKey) error {
	var missing []domain.CallKey
	for _, k := range keys {
		if _, ok := a.resumed[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	answers, err := a.d.p.Settlements.Answers(ctx, a.spec.Run, missing)
	if err != nil {
		return fmt.Errorf("read answers: %w", err)
	}
	for _, st := range answers {
		if st.Intent == domain.IntentApproval && len(st.Display) > 0 {
			// Only the card: the call never ran again, so its result does
			// not deliver the approval as a resumed one does.
			a.resumed[st.Key] = domain.Settlement{Display: st.Display, Status: st.Status}
		}
	}
	return nil
}

func callNeedsWorld(name string, tr tool.Traits, args string) bool {
	return tr.Needs.World || toolsdomain.CallNeedsWorld(name, args)
}

// openCallNeedsWorld reports whether open call c needs the environment's World.
// Caller holds mu.
func (a *attempt) openCallNeedsWorld(c domain.OpenCall) bool {
	raw, ok := a.activeTraits[c.Name]
	if !ok && a.d.p.Tools != nil {
		raw, _ = a.d.p.Tools.Traits(c.Name)
	}
	return callNeedsWorld(c.Name, raw, a.calls[c.Key].Args)
}

// priorEnvSwitchUnresolved reports whether an earlier Environment call in
// the same assistant turn k.Node is still awaiting approval or ended without
// succeeding, without a later Environment succeeding. Only applied to
// !callNeedsWorld calls so long outputs never spill onto an old focus while
// World-dependent calls after a synchronous failure keep running on the
// current focus. Caller holds mu.
func (a *attempt) priorEnvSwitchUnresolved(k domain.CallKey) bool {
	unresolved := false
	for i := range k.Ordinal {
		pk := domain.CallKey{Node: k.Node, Ordinal: i}
		c, ok := a.calls[pk]
		if !ok || !toolsdomain.ChangesEnvironment(c.Name, c.Args) {
			continue
		}
		if _, open := a.view.OpenCall(pk); open {
			unresolved = true
			continue
		}
		rn, found := a.resultNodeByWire(c.WireID)
		if !found {
			continue
		}
		if res, ok := rn.Result(); ok {
			unresolved = res.Status != wire.ToolOK
		}
	}
	return unresolved
}

func (a *attempt) resultNodeByWire(wireID string) (wire.Node, bool) {
	for i := len(a.entries) - 1; i >= 0; i-- {
		n, ok := a.entries[i].Entry.(wire.Node)
		if !ok || n.Role != wire.RoleTool {
			continue
		}
		if r, ok := n.Result(); ok && r.CallID == wireID {
			return n, true
		}
	}
	return wire.Node{}, false
}
