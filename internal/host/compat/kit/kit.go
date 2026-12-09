// Package kit is what every compat subpackage shares: the native services the
// old routes translate into, the old error body {code,error} with its
// status table, and the mapping between old and native ids.
package kit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	captureapp "github.com/mochyai/mochy/internal/capture/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
)

// MaxWriteBody bounds the body of an agent, model or channel write. The old
// handlers read any size, so the bound is only a guard on process memory:
// it sits well above what these bodies can usefully hold (the largest model
// window is about a million tokens, a few MiB of prompt text).
const MaxWriteBody = 16 << 20

// Branches are the conversation reads of the old chat ids: the branch a
// threadId alone means, and the tree a sessionId's branch is in (deleted
// marks it deleted); conversation/data.Store has both.
type Branches interface {
	LastActiveBranch(ctx context.Context, owner kernel.OwnerID, tree kernel.TreeID) (kernel.BranchID, error)
	Status(ctx context.Context, b kernel.BranchID) (convdomain.BranchStatus, error)
}

// BranchOwners reads who owns a branch, so a session route answers 403 for
// someone else's; ErrNoBranch when there is no live branch.
type BranchOwners interface {
	BranchOwner(ctx context.Context, b kernel.BranchID) (kernel.OwnerID, error)
}

// Owners are BranchOwners and BranchTrees over conversation's branch
// status: a purged branch is ErrNoBranch; a deleted one is still its
// owner's, which the routes after it answer as gone.
type Owners struct{ Branches Branches }

func (o Owners) BranchOwner(ctx context.Context, b kernel.BranchID) (kernel.OwnerID, error) {
	owner, _, err := o.BranchTree(ctx, b)
	return owner, err
}

func (o Owners) BranchTree(ctx context.Context, b kernel.BranchID) (kernel.OwnerID, kernel.TreeID, error) {
	st, err := o.Branches.Status(ctx, b)
	if errors.Is(err, convdomain.ErrBranchDeleted) {
		return "", "", fmt.Errorf("%w: %s: %w", ErrNoBranch, b, err)
	}
	return st.Owner, st.Tree, err
}

// Inbox holds the inbox use cases the old inbox routes call.
type Inbox struct {
	Withdraw    *inboxapp.WithdrawItem
	Queue       *inboxapp.ListQueue
	Turns       *inboxapp.ListTurns
	ItemAt      *inboxapp.ItemAt
	SetDelivery *inboxapp.SetDelivery
}

// Agents holds the agent use cases and the deployment facts the old
// /agents, /registry and /skills routes and the chat request config read.
// Groups are the tool groups this process registered; ClientGroups those
// of tools every run has (AskUserQuestion's), which the old routes never
// list as a switch. DefaultModel is the deployment's default model key.
type Agents struct {
	List         *agentapp.ListAgents
	Get          *agentapp.GetAgent
	Create       *agentapp.CreatePreset
	Update       *agentapp.UpdatePreset
	Delete       *agentapp.DeletePreset
	Reorder      *agentapp.ReorderPresets
	Skills       *agentapp.ListSkills
	Defaults     *agentapp.DefaultConfig
	DefaultModel string
	Groups       []string
	ClientGroups []string
}

// Prefs are the owners of the old account preferences: memory's switch,
// capture's consent (experience_improvement_enabled) and, in
// ModelSettings, model's manual_channel_switch. Watch yields after any of
// them may have changed for owner, a reconnect resync included, until ctx
// ends; nil when the process has no hint transport.
type Prefs struct {
	Memory  *memoryapp.SettingsService
	Consent *captureapp.Consent
	Watch   func(ctx context.Context, owner kernel.OwnerID) <-chan struct{}
	// Tx is the store the three owners share: a PUT writes every switch it
	// names in one Tx, as the old system did.
	Tx store.DB
}

// Experience are capture's recording use cases: the turn upload every
// signed-in user makes and the admin's reads. A nil Upload mounts no
// recording route.
type Experience struct {
	Upload     *captureapp.UploadTurn
	Recordings captureapp.Recordings
}

// Services are the whole native services the compat routes translate into;
// wire builds them from the stack. agent/app's DecodeRunConfig is a
// package function and needs no field. Memory is nil where memory is off.
type Services struct {
	Memory    *memoryapp.Service
	Admission *runapp.Admission
	SendNow   *runapp.SendNow
	Queries   *runapp.Queries
	StopByKey *runapp.StopByKey
	Exec      *execapp.Service
	Inbox     Inbox
	// Questions are inbox's question use cases the old question routes call.
	Questions    *inboxapp.Questions
	Branches     Branches
	BranchAccess *actapp.BranchAccess
	// Runs and Streams are the reads the old session-addressed routes
	// need beyond the use cases: a branch's last run with its admit key,
	// and the stream head the old cursors are numbered against.
	Runs    Runs
	Streams Streams
	Models  *modelapp.Catalog
	// Channels, ModelSettings and Router serve the old /models and
	// /providers routes with Models; ModelSettings lists the deployment's
	// own channels. OfficialModels are the client keys of the models only
	// they serve, which the old system listed apart from the user's
	// catalog.
	Channels      *modelapp.Channels
	ModelSettings *modelapp.Settings
	Router        *modelapp.Router
	// Probe reads a channel's model list, key and balance for the old
	// /providers/probe and /providers/{id}/balance (main #161); nil leaves
	// them unmounted.
	Probe          *modelapp.Probe
	OfficialModels []string
	Agents         Agents
	Prefs          Prefs
	Experience     Experience
	Sessions       Sessions
	Activity       Activity
	Files          Files
	// Space is the owner's cloud space the old /cloud-space routes and
	// their signed uploads reach.
	Space *filesapp.Space
	// Imports is conversation's import of the old import route.
	Imports *convapp.Import
	// Registry is the deployment's Extras registry the old protocol's
	// messages convert with: stored nodes into the messages the old
	// history shows, imported messages into nodes.
	Registry *wire.Registry
	// Environments are environment's user use cases the old /containers
	// routes and the upload into an environment call; UploadLimit bounds
	// one upload, and TerminalOrigins are the origins besides the
	// request's own the terminal WebSocket accepts.
	Environments    *envapp.UserEnvironments
	UploadLimit     int64
	TerminalOrigins []string
	// Machines serve the old device routes; a nil Service leaves them
	// unmounted, as user machines off did.
	Machines Machines

	// Balance reads an owner's balance on a deployment channel, granting
	// it on the first read, for the official channel list.
	Balance *usageapp.Balance

	// Draining is true once the process received its stop signal: only
	// then does the old chat queue a message and answer 503
	// SERVICE_UNAVAILABLE to the rest (old internal/service/shutdown.go
	// shuttingDown); a booting process answers normally.
	Draining func() bool
	Clock    kernel.Clock
	Logger   *slog.Logger
}

// Machines are the device routes' use cases and the client's download
// folder (the old machines.download_url).
type Machines struct {
	Service     *machineapp.Service
	DownloadURL string
	// HostOnly: the server's own host is its only machine and no other
	// computer can reach it to pair, as on the desktop; only the lists are
	// served.
	HostOnly bool
}

// Log returns Logger, or slog's default when it is unset.
func (s Services) Log() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}
