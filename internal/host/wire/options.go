package wire

import (
	"context"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"io"
	"io/fs"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/tools/web"
)

// Options are what a binary injects beyond the catalog (decision M25).
type Options struct {
	// LocalMachine registers and connects desktop's local machine; cmd/desktop
	// supplies it because inproc links only there.
	LocalMachine func(ctx context.Context, svc *machineapp.Service, owner kernel.OwnerID, install string) (io.Closer, error)
	// FgWindow is how long a delegation stays in the foreground; zero is
	// DefaultFgWindow.
	FgWindow time.Duration
	// WebAllowPrivate lets WebFetch reach private networks; RawConfig's
	// WebFetchAllowPrivate turns it on as well.
	WebAllowPrivate bool
	// Search is the web search backend the binary chose; nil registers no
	// WebSearch. Fetch is the hosted backend WebFetch goes through; nil
	// fetches directly behind the dial guard.
	Search web.Searcher
	Fetch  web.Fetcher
	// Version is the build version GET /api/health reports.
	Version string
	// Frontend holds the built frontend host serves outside /api/; nil
	// serves none.
	Frontend fs.FS
	// Deploy is the deployment config's eino block; nil configures no
	// catalog or channel defaults, and agent defaults that enable every
	// tool group.
	Deploy *DeployConfig
	// SkillsDirs is the comma-separated global skill directories (the old
	// SKILLS_DIRS); empty has no global skills.
	SkillsDirs string
	// SiteURL is this deployment's site address, which known channels'
	// requests may carry (OpenRouter's HTTP-Referer); empty sends none.
	SiteURL string
	// BaseURL is the backend's public address (the old server.base_url).
	// The terminal WebSocket accepts its origin and SiteURL's besides the
	// request's own, as the old server did.
	BaseURL string
	// Memory is the deployment's memory configuration; memory is off
	// unless it has Enabled.
	Memory memorydomain.Config
	// RetryBackoff replaces the wait before each retry of a model call; nil
	// is the retry curve (model/domain.Backoff).
	RetryBackoff func(attempt int) time.Duration
	// Machines turns user machines on; nil leaves them off.
	Machines *Machines
}
