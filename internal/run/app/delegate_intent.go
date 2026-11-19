package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// DelegationIntent is what the Agent tool encodes into
// tool.Deferred.Intent. Task is the prompt, Title the sub-agent's
// description; Agent runs it as a saved agent, Fork continues the parent's
// conversation on a new branch, Session continues an earlier sub-agent's
// branch and Background starts it in the background. Call is the model's
// id of the call, which its card and the sub-agent's origin name.
type DelegationIntent struct {
	Agent      *AgentSelection `json:"agent,omitempty"`
	Task       string          `json:"task"`
	Title      string          `json:"title,omitempty"`
	Fork       bool            `json:"fork,omitempty"`
	Session    kernel.BranchID `json:"session,omitempty"`
	Background bool            `json:"background,omitempty"`
	Call       string          `json:"call,omitempty"`
}

// The Agent tool's refusals, word for word the old ones.
var (
	ErrDelegateNoPrompt      = errors.New("prompt is required")
	ErrDelegateNoTitle       = errors.New("description is required")
	ErrDelegateAgentSession  = errors.New("agent_id only applies to a new sub-agent: a session_id keeps the configuration it ran with")
	ErrDelegateForkAgent     = errors.New("fork and agent_id cannot be combined: a fork always runs with your own configuration")
	ErrDelegateForkSession   = errors.New("fork only applies to a new sub-agent, not to session_id")
	ErrDelegateOutsideRun    = errors.New("the Agent tool is only available inside a conversation run")
	ErrDelegateForkAgain     = errors.New("you are a fork already: do this task yourself instead of forking again")
	errDelegateNotChild      = "is not a sub-agent started by this conversation"
	errDelegateNoEarlierRun  = "has no earlier run to continue"
	errDelegatePromptTooLong = "sub-agent prompt is too large (%d bytes; limit %d)"
)

// MaxSpawnDepth counts sub-agent levels below a user conversation.
const MaxSpawnDepth = 3

// maxIntentBytes bounds an encoded delegation, the old task payload limit.
const maxIntentBytes = 1 << 20

// EncodeIntent checks in's own fields, then encodes it.
func EncodeIntent(in DelegationIntent) ([]byte, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(in)
	if err == nil && len(b) > maxIntentBytes {
		return nil, fmt.Errorf(errDelegatePromptTooLong, len(b), maxIntentBytes)
	}
	return b, err
}

func DecodeIntent(b []byte) (DelegationIntent, error) {
	var in DelegationIntent
	if err := json.Unmarshal(b, &in); err != nil {
		return DelegationIntent{}, fmt.Errorf("%w: %w", ErrBadIntent, err)
	}
	if err := in.validate(); err != nil {
		return DelegationIntent{}, fmt.Errorf("%w: %w", ErrBadIntent, err)
	}
	return in, nil
}

// validate is the old argument rules, in the old order.
func (in DelegationIntent) validate() error {
	switch {
	case strings.TrimSpace(in.Task) == "":
		return ErrDelegateNoPrompt
	case strings.TrimSpace(in.Title) == "" && in.Session == "":
		return ErrDelegateNoTitle
	case in.Agent != nil && in.Session != "":
		return ErrDelegateAgentSession
	case in.Fork && in.Agent != nil:
		return ErrDelegateForkAgent
	case in.Fork && in.Session != "":
		return ErrDelegateForkSession
	}
	return nil
}

// Delegations checks an Agent call against the spawn tree before it
// parks, so a refusal is the call's own result and opens nothing.
type Delegations struct {
	runs     RunStore
	branches BranchReader
}

func NewDelegations(runs RunStore, branches BranchReader) *Delegations {
	return &Delegations{runs: runs, branches: branches}
}

// Check refuses in for parent: a follow-up to anything but a direct
// sub-agent of the parent's conversation; a new
// sub-agent past MaxSpawnDepth; a fork from a fork, which would repeat the
// delegation it inherited instead of doing the task.
func (d *Delegations) Check(ctx context.Context, owner kernel.OwnerID, parent kernel.RunID, in DelegationIntent) error {
	if err := in.validate(); err != nil {
		return err
	}
	if parent == "" {
		return ErrDelegateOutsideRun
	}
	p, err := d.runs.Get(ctx, parent)
	if errors.Is(err, domain.ErrRunNotFound) {
		return ErrDelegateOutsideRun
	}
	if err != nil {
		return err
	}
	if in.Session != "" {
		return d.checkSession(ctx, owner, p, in.Session)
	}
	depth, fork, err := spawnDepth(ctx, d.runs, p)
	switch {
	case err != nil:
		return err
	case depth+1 > MaxSpawnDepth:
		return fmt.Errorf("sub-agents can nest at most %d levels deep; do this task yourself", MaxSpawnDepth)
	case in.Fork && fork:
		return ErrDelegateForkAgain
	}
	return nil
}

// checkSession admits a follow-up to a direct child of p's tree and
// owner, whether b is running or idle.
func (d *Delegations) checkSession(ctx context.Context, owner kernel.OwnerID, p domain.Record, b kernel.BranchID) error {
	st, err := d.branches.Status(ctx, b)
	if err != nil || st.Deleted || st.Owner != owner {
		return fmt.Errorf("session_id %q %s", b, errDelegateNotChild)
	}
	origin, err := d.runs.Origin(ctx, b)
	if err != nil {
		return err
	}
	if origin == nil {
		last, err := d.runs.Last(ctx, b)
		if err != nil {
			return err
		}
		if last == nil {
			return fmt.Errorf("session_id %q %s", b, errDelegateNoEarlierRun)
		}
	}
	if origin == nil || origin.Owner != owner || origin.ParentTree != p.Tree {
		return fmt.Errorf("session_id %q %s", b, errDelegateNotChild)
	}
	return nil
}

// spawnDepth is how many sub-agent levels r runs below the user's
// conversation, and whether r is a fork: its original parent shares its
// tree. Independent wake runs retain the same branch source.
func spawnDepth(ctx context.Context, runs RunStore, r domain.Record) (depth int, fork bool, err error) {
	branch := r.Branch
	for depth < maxLineage {
		origin, err := runs.Origin(ctx, branch)
		if err != nil {
			return 0, false, err
		}
		if origin == nil {
			break
		}
		if depth == 0 {
			fork = origin.ParentTree == r.Tree
		}
		depth++
		branch = origin.ParentBranch
	}
	return depth, fork, nil
}
