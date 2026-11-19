package chat

import (
	"context"
	"errors"
	"fmt"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Errors of the old ids; the stream reports them as invalid_thread and
// invalid_session.
var (
	errInvalidThread  = errors.New("chat: invalid thread")
	errInvalidSession = errors.New("chat: invalid session")
)

// selection is the agent choice of rq, as old internal/service/chat.go
// resolveRunConfig. An agent_config is the run's whole config: its prompt
// and, in agent mode, its tools and skills; in chat mode it gives only the
// prompt. In agent mode an agent beside it is the preset the run is
// recorded as, so its replies carry that agent's id and name; nothing of
// the preset's own settings applies. Without one, agent names a preset, in chat mode run as a chat
// (its prompt and model, no tools, skills or agent id); agent mode alone is
// an empty agent config with the request's system_prompt, and chat (also
// when nothing is chosen) is the request's system_prompt or the built-in
// chat. model is a catalog key, id or name
// (empty: the deployment default); thinking is the level word as sent,
// which routing maps onto the model's ladder. A continue choosing nothing
// keeps the last run's config.
func (d *deps) selection(ctx context.Context, owner kernel.OwnerID, rq request) (*runapp.AgentSelection, error) {
	if rq.cont && rq.agent == "" && rq.mode == "" && rq.model == "" && rq.thinking == nil &&
		rq.config == nil && rq.systemPrompt == "" {
		return nil, nil
	}
	sel := &runapp.AgentSelection{}
	switch chat := rq.mode == string(agentdomain.ModeChat); {
	case rq.config != nil && chat:
		sel.SystemPrompt = rq.config.SystemPrompt
	case rq.config != nil:
		sel.PresetID = rq.agent
		sel.Inline = &runapp.InlineAgent{Instructions: rq.config.SystemPrompt,
			Tools: d.agents.RunGroups(rq.config.Tools), Skills: append([]string{}, rq.config.Skills...)}
	case rq.agent != "":
		sel.PresetID, sel.Chat = rq.agent, chat
	case rq.mode == string(agentdomain.ModeAgent):
		sel.Inline = &runapp.InlineAgent{Instructions: rq.systemPrompt, Tools: d.agents.RunGroups(nil), Skills: []string{}}
	default:
		sel.SystemPrompt = rq.systemPrompt
	}
	if sel.Inline == nil && sel.PresetID == "" && sel.SystemPrompt == "" {
		sel.PresetID = agentdomain.BuiltinPrefix + string(agentdomain.ModeChat)
	}
	if rq.model != "" {
		entries, err := d.models.List(ctx, owner)
		if err != nil {
			return nil, err
		}
		sel.Model = rq.model
		if m := modelapp.FindModel(entries, rq.model); m != nil {
			sel.Model = string(m.ID)
		}
	}
	sel.Thinking = rq.thinking
	return sel, nil
}

// admit translates rq: continue runs on the addressed branch; a
// regenerate or a branching send runs on a new branch of the tree; a
// sessionId sends on that branch, queueing behind a busy run; a threadId
// alone sends on the tree's last active branch; neither starts a tree.
// queue stores the message as a pending turn and admits no run.
func (d *deps) admitRequest(ctx context.Context, p kernel.Principal, rq request, queue bool) (runapp.AdmitOutput, error) {
	sel, err := d.selection(ctx, p.Owner, rq)
	if err != nil {
		return runapp.AdmitOutput{}, err
	}
	switch {
	case rq.regenerate:
		return d.regenerate(ctx, p, rq, sel)
	case rq.branching():
		return d.fork(ctx, p, rq, sel)
	}
	if rq.session == "" && rq.thread == "" {
		return d.admit.AdmitRun(ctx, p, runapp.AdmitRunInput{Target: rundomain.NewTree(), Key: rq.key,
			Message: rq.message, ClientID: rq.clientID, Agent: sel, Queue: queue, Mount: rq.mount})
	}
	b, err := d.branchOf(ctx, p, rq)
	if err != nil {
		return runapp.AdmitOutput{}, err
	}
	if rq.cont {
		if err := d.continueRoute(ctx, p.Owner, b, rq); err != nil {
			return runapp.AdmitOutput{}, err
		}
		return d.admit.ContinueWith(ctx, p, runapp.ContinueInput{Branch: b, Key: rq.key, Agent: sel, Mount: rq.mount})
	}
	return d.admit.Send(ctx, p, runapp.SendInput{Branch: b, Key: rq.key, Message: rq.message,
		ClientID: rq.clientID, Agent: sel, Queue: queue, Mount: rq.mount})
}

// continueRoute records where the continue starts, which the admission
// after it must find, on a branch of the caller's only: the record is
// keyed by the caller and the branch, so on another owner's branch it
// would be an orphan row. Another owner's branch is the admission's
// refusal (run/domain.CheckOwner), and a missing one its error, so the
// stream answers as the admission would and nothing is written.
func (d *deps) continueRoute(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, rq request) error {
	st, err := d.branches.Status(ctx, b)
	if err == nil {
		err = rundomain.CheckOwner(owner, st.Owner)
	}
	if err != nil {
		return err
	}
	return d.routes.Continue(ctx, owner, b, string(rq.key), rq.switchChannel, rq.channel)
}

// branchOf is the branch rq sends on: its sessionId's, which a threadId
// given beside it must be the tree of (old internal/service/chat.go:460-467
// prepareRun answered ErrForbidden), or the threadId's last active branch.
func (d *deps) branchOf(ctx context.Context, p kernel.Principal, rq request) (kernel.BranchID, error) {
	if rq.session == "" {
		t, err := kit.Thread(rq.thread)
		if err != nil {
			return "", fmt.Errorf("%w: %w", errInvalidThread, err)
		}
		return d.branches.LastActiveBranch(ctx, p.Owner, t)
	}
	b, err := kit.Session(rq.session)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errInvalidSession, err)
	}
	if rq.thread == "" {
		return b, nil
	}
	st, err := d.branches.Status(ctx, b)
	switch {
	case errors.Is(err, convdomain.ErrBranchNotFound):
		return "", fmt.Errorf("%w: %w", errInvalidSession, err)
	case err != nil:
		return "", err
	case string(st.Tree) != rq.thread:
		return "", fmt.Errorf("%w: thread %s is not session %s's", rundomain.ErrForbidden, rq.thread, b)
	}
	return b, nil
}

// regenerate reruns the addressed branch on a new one, at the client's
// parent message or the branch's last visible user message (old
// internal/service/chat.go:389-416). A root regenerate or one naming no
// conversation is ErrRegenerateNeedsBranch; a threadId that is not the
// branch's tree is ErrForbidden.
func (d *deps) regenerate(ctx context.Context, p kernel.Principal, rq request, sel *runapp.AgentSelection) (runapp.AdmitOutput, error) {
	if rq.fromRoot || rq.session == "" && rq.thread == "" {
		return runapp.AdmitOutput{}, rundomain.ErrRegenerateNeedsBranch
	}
	b, err := d.branchOf(ctx, p, rq)
	if err != nil {
		return runapp.AdmitOutput{}, err
	}
	in := runapp.RegenerateInput{Branch: b, Key: rq.key, Agent: sel, Mount: rq.mount}
	if rq.thread != "" {
		if in.Tree, err = kit.Thread(rq.thread); err != nil {
			return runapp.AdmitOutput{}, fmt.Errorf("%w: %w", errInvalidThread, err)
		}
	}
	if rq.parent != nil {
		in.AtNo = *rq.parent
	}
	return d.admit.Regenerate(ctx, p, in)
}

// fork sends rq's message on a new branch of the threadId's tree, below
// the parent message or, fromRoot, before its first one. The old server
// resolved the tree from threadId alone.
func (d *deps) fork(ctx context.Context, p kernel.Principal, rq request, sel *runapp.AgentSelection) (runapp.AdmitOutput, error) {
	t, err := kit.Thread(rq.thread)
	if err != nil {
		return runapp.AdmitOutput{}, fmt.Errorf("%w: %w", errInvalidThread, err)
	}
	target := rundomain.ForkFromRoot(t)
	if !rq.fromRoot {
		target = rundomain.ForkAtNo(t, *rq.parent)
	}
	return d.admit.AdmitRun(ctx, p, runapp.AdmitRunInput{Target: target, Key: rq.key, Message: rq.message, Mount: rq.mount,
		ClientID: rq.clientID, Agent: sel})
}

// branching reports a send on a new branch: fromRoot or below a parent.
func (rq request) branching() bool { return rq.fromRoot || rq.parent != nil }
