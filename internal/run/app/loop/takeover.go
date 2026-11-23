package loop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// stopTimeout bounds the last writes of a stopped or handed-off attempt
// on a detached ctx.
const stopTimeout = 10 * time.Second

// takeover settles the calls an earlier gen left open (D-al-6): results
// for settled, denied and interrupted calls are written here; calls to run
// again stay open for the first boundary to dispatch. The calls of a round
// cut short are never dispatched: the first boundary ends the run, whose
// end closes them.
func (a *attempt) takeover(ctx context.Context) error {
	if len(a.view.Open) == 0 || a.view.CutShort() {
		return nil
	}
	settled, err := a.settlements(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	acts := domain.PlanTakeover(a.view, a.traits, settled)
	var interrupted []domain.CallKey
	for _, act := range acts {
		switch {
		case act.Kind == domain.ActInterrupted:
			interrupted = append(interrupted, act.Key)
		case act.Kind == domain.ActRedispatch && (act.Settle.Child != "" || len(act.Settle.Display) > 0):
			a.resumed[act.Key] = act.Settle
		}
	}
	err = a.adopt(ctx, a.ordinary(interrupted))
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

// settlements reads the persisted settlements of the open calls: answers
// from the inbox, and the results of delegated child executions.
func (a *attempt) settlements(ctx context.Context) (map[domain.CallKey]domain.Settlement, error) {
	keys := make([]domain.CallKey, len(a.view.Open))
	for i, c := range a.view.Open {
		keys[i] = c.Key
	}
	answers, err := a.d.p.Settlements.Answers(ctx, a.spec.Run, keys)
	if err != nil {
		return nil, fmt.Errorf("read answers: %w", err)
	}
	out := make(map[domain.CallKey]domain.Settlement, len(keys))
	for _, s := range answers {
		out[s.Key] = s
	}
	for _, c := range a.view.Open {
		kind := a.traits(c.Name).Defers
		if kind != tool.DeferDelegation && kind != tool.DeferSessionMessage {
			continue
		}
		s, err := a.d.p.Settlements.ReadResult(ctx, a.exec(c.Key), kind)
		if err != nil {
			return nil, fmt.Errorf("read %s result: %w", c.Name, err)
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
	}
	return out, nil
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
	for _, s := range a.ordinary(keys) {
		if _, ok := a.execLeases[s.Exec]; !ok {
			unheld = append(unheld, s)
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
		question := a.traits(a.calls[act.Key].Name).Defers == tool.DeferQuestion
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
