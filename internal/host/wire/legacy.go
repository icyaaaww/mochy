package wire

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	identityapp "github.com/mochyai/mochy/internal/identity/app"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/store"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedata "github.com/mochyai/mochy/internal/usage/data"
)

// ErrRootKeyDiffers: the deployment's root key is not the old key in
// hex, so upstream would see every user under a new hash.
var ErrRootKeyDiffers = errors.New("wire: the root key is not the old deployment's key")

// LegacyInput is an import of the old database into the store the plan
// names: the old database and blobs, the old channel-key master key and
// the identity the deployment authenticates with. NewRootKey accepts a
// configured root key other than the old one; upstream then sees every
// user under a new hash.
type LegacyInput struct {
	Source     legacyapp.V0
	Blobs      legacyapp.V0Blobs
	OldKey     []byte
	Identity   legacydomain.Identity
	NewRootKey bool
}

// Import runs the import on db with the stack the server would build on
// it; it starts no loop and serves nothing. A single-process form without
// a stored root key stores the old key as it; another root key is refused
// unless in.NewRootKey.
func (a *Assembler) Import(ctx context.Context, plan hostdomain.DeploymentPlan, db store.DB, in LegacyInput) (*legacyapp.Report, error) {
	root, err := a.importRoot(plan, in)
	if err != nil {
		return nil, err
	}
	keys, err := DeriveKeys(root)
	if err != nil {
		return nil, err
	}
	s, err := buildStack(ctx, db, keys, plan, a.cat, a.opt, "", nil, nil)
	if err != nil {
		return nil, err
	}
	defer s.releaseBlob()
	// What an import queues (reclaiming an image's upload) is claimed by
	// the server that starts on the store next.
	if err := RegisterKinds(s.Kinds, s.Jobs, nil); err != nil {
		return nil, err
	}
	memRestore := memoryapp.NewRestore(db, memorydata.Binder(db), s.memoryCloud())
	if s.Memory != nil {
		memRestore = memRestore.WithWork(s.Queue, s.Clock)
	}
	deps := legacyapp.Deps{Source: in.Source, Blobs: in.Blobs, OldKey: in.OldKey, Identity: in.Identity,
		Accounts: identityapp.NewImportAccount(identitydata.NewAccounts(db)),
		Conv:     convapp.NewRestore(s.convTx, db.Process()),
		Inbox:    inboxapp.NewReserveSeq(s.inboxTx),
		Usage:    usageapp.NewRestore(db, usagedata.Bind),
		Memory:   memRestore,
		Runs:     actapp.NewRestoreRuns(db, s.Activity.Bind),
		Presets:  agentapp.NewCreatePreset(s.Agents, s.Model.Models, s.Tools, s.AgentCfg.Global, s.AgentCfg.User),
		Catalog:  s.Model.Models, Channels: s.Model.ChannelOps, Images: s.Files.Keys, Space: s.Files.Space,
		API: s.compatAPI(func() bool { return false }), Registry: s.Registry, Log: slog.Default()}
	return legacyapp.NewImport(deps).Do(ctx)
}

// importRoot is the root key the import writes under: the old key in hex,
// which a single-process form stores when it has none.
func (a *Assembler) importRoot(plan hostdomain.DeploymentPlan, in LegacyInput) (kernel.Secret, error) {
	want := kernel.NewSecret(legacydomain.RootKey(in.OldKey))
	configured := plan.Cfg.RootKey
	if configured.Reveal() == "" && plan.SingleProcess {
		k, err := a.rks.Load()
		switch {
		case errors.Is(err, app.ErrNoRootKey):
			if err := a.rks.Create(want); err != nil && !errors.Is(err, app.ErrExists) {
				return kernel.Secret{}, err
			}
			return a.rks.Load()
		case err != nil:
			return kernel.Secret{}, err
		}
		configured = k
	}
	if configured.Reveal() == "" {
		return kernel.Secret{}, fmt.Errorf("%w: set MOCHY_ROOT_KEY to the old key in hex (import-v0 -write-root-key)", app.ErrRootKeyRequired)
	}
	if configured.Reveal() != want.Reveal() && !in.NewRootKey {
		return kernel.Secret{}, ErrRootKeyDiffers
	}
	return configured, nil
}

// memoryCloud is the memory root in the owners' cloud space.
func (s *stack) memoryCloud() memorydata.Cloud {
	f := s.Files
	return memorydata.Cloud{Lister: filesapp.NewListSpace(f.DB, f.Bind, f.Config),
		Reader:  filesapp.NewReadEntry(f.DB, f.Bind, f.Blob.Store, f.Config),
		Writer:  filesapp.NewWriteEntry(f.DB, f.Bind, f.Blob.Store, f.Clock, f.Config),
		Deleter: filesapp.NewDeleteEntry(f.DB, f.Bind, f.Clock, f.Config)}
}
