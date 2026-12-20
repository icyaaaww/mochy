// Package app holds the host use cases (Boot, Drain, capabilities,
// readiness), the ProcessHolder, the ProviderCatalog and the ports host's
// adapters implement. It imports no form-selected provider package.
package app

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var (
	// ErrProviderNotLinked: the plan needs a provider this binary did not
	// register in its catalog.
	ErrProviderNotLinked = errors.New("host: provider not linked")
	// ErrRootKeyRequired: no root key and the form may not generate one.
	ErrRootKeyRequired = errors.New("host: root key required")
	// ErrNoRootKey: RootKeyStore holds no key yet.
	ErrNoRootKey = errors.New("host: no root key stored")
	// ErrExists: RootKeyStore already holds a key; it is left unchanged.
	ErrExists = errors.New("host: root key exists")
	// ErrBootInterrupted: a drain began before Boot finished.
	ErrBootInterrupted = errors.New("host: boot interrupted by drain")
)

// BlobPath is where host/httpapi mounts BlobProvider.Handler; a localfs
// provider signs its URLs under this BaseURL.
const BlobPath = "/api/blob"

// SignedPath is where host/httpapi mounts the routes that carry their own
// signed grant instead of the caller's credentials (a cloud space upload
// the old frontend sends with a bare client).
const SignedPath = "/api/signed"

// BlobProvider is a constructed blob provider.
type BlobProvider struct {
	Store blob.Store
	// Handler is non-nil only for localfs; it checks its own HMAC.
	Handler http.Handler
	// Closer releases the provider when its Runtime closes; nil when there
	// is nothing to release.
	Closer io.Closer
	// Bucket and KeyPrefix carry the object-store namespace for S3 providers.
	Bucket    string
	KeyPrefix string
}

// IdentityProvider is a constructed identity provider.
type IdentityProvider struct {
	Provider identity.Provider
	// Local is non-nil only for identity/local: desktop's fixed External.
	Local *identity.External
	// BootID is non-empty for identity/local: a crypto-random per-process ID
	// used to bind local preview cookies to the current process lifetime.
	BootID string
	// Admins is the operator's allowlist for the provider's subjects
	// (OIDC_ADMIN_SUBS); a single-user subject is admin without it.
	Admins []identitydomain.SubjectRef
}

// Assembler builds the production stack on an open store.
type Assembler interface {
	// Migrations is a static list.
	Migrations() []store.Migrations
	// ready is the process's readiness (CheckReadiness), which /readyz
	// and the routes that refuse or queue work while draining read.
	Assemble(ctx context.Context, plan domain.DeploymentPlan, db store.DB, ready func() Readiness) (Runtime, error)
}

// Runtime is an assembled stack.
type Runtime interface {
	// Start brings the stack up; each step is idempotent.
	Start(ctx context.Context) error
	// Drain yields at committed boundaries, then shuts the listener down,
	// forcing it at ctx's deadline. It may be called more than once.
	Drain(ctx context.Context) error
	// Close runs only after Drain and does not close the store.
	Close() error
	Handler() http.Handler
	// Addr is valid after Start succeeds.
	Addr() string
	// Capabilities is the deployment capabilities derived during assembly.
	Capabilities() domain.Capabilities
}

// InstallIDSource yields this installation's stable id (desktop only).
type InstallIDSource interface {
	// InstallID generates the id on first call and returns it ever after.
	InstallID() (string, error)
}

// RootKeyStore keeps the root key of a single-process form.
type RootKeyStore interface {
	// Load returns ErrNoRootKey when no key is stored.
	Load() (kernel.Secret, error)
	// Create returns ErrExists when a key is stored, leaving it unchanged.
	Create(k kernel.Secret) error
}
