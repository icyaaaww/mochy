//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mochyai/mochy/internal/blob/localfs"
	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/local"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/transport/inproc"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/sqlite"
)

// desktop is one boot of the desktop form over a state directory: store,
// blobs, the host's own files and the local machine's exec state all live
// under it, behind the store's directory lock.
type desktop struct {
	boot  *app.Boot
	drain *app.Drain
	in    app.BootInput
}

func newDesktop(cfg config) (*desktop, error) {
	stateDir, err := filepath.Abs(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	sd, err := hostdata.Open(stateDir)
	if err != nil {
		return nil, err
	}
	p := local.New()
	if cfg.LaunchToken != "" {
		if p, err = local.WithToken(cfg.LaunchToken); err != nil {
			return nil, fmt.Errorf("desktop: %s: %w", LaunchTokenEnv, err)
		}
	}
	ext := p.External()
	cat := app.ProviderCatalog{
		Store: map[domain.EngineKind]func(hintbus.New) func(context.Context, string, []store.Migrations) (store.DB, error){
			domain.EngineSQLite: sqlite.OpenWith,
		},
		Blob: map[domain.BlobKind]func(domain.RawConfig) (app.BlobProvider, error){
			domain.BlobLocalFS: openBlob,
		},
		Identity: map[domain.IdentityKind]func(domain.RawConfig, identity.BuiltinDeps) (app.IdentityProvider, error){
			domain.IdentityLocal: func(domain.RawConfig, identity.BuiltinDeps) (app.IdentityProvider, error) {
				return app.IdentityProvider{Provider: p, Local: &ext}, nil
			},
		},
	}
	asm := wire.New(cat, sd, sd, wire.Options{LocalMachine: localMachine(filepath.Join(stateDir, "exec"))})
	clk := wallclock.Clock{}
	boot := app.NewBoot(cat, asm, clk)
	return &desktop{
		boot:  boot,
		drain: app.NewDrain(boot.Process(), clk),
		in: app.BootInput{
			Bin: domain.BinaryDesktop,
			Cfg: domain.RawConfig{
				DSN:               "sqlite:" + stateDir,
				BlobDir:           filepath.Join(stateDir, "blob"),
				ExperienceBlobDir: filepath.Join(stateDir, "experience-blobs"),
				Listen:            cfg.Listen,
				Timings:           cfg.Timings,
			},
			LaunchToken: p.LaunchToken(),
		},
	}, nil
}

func openBlob(cfg domain.RawConfig) (app.BlobProvider, error) {
	s, err := localfs.New(localfs.Config{Root: cfg.BlobDir, BaseURL: app.BlobPath})
	if err != nil {
		return app.BlobProvider{}, err
	}
	return app.BlobProvider{Store: s, Handler: s.Handler(), Closer: s}, nil
}

// hostEnvPrefix names the desktop server's own variables: its root key,
// launch token, DSN, settings and channel keys. The local machine runs in
// this process, so commands get the user's environment without them.
const hostEnvPrefix = "MOCHY_"

// userEnv is env without the server's own variables.
func userEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, hostEnvPrefix) {
			out = append(out, kv)
		}
	}
	return out
}

// localMachine registers this host as the owner's local machine and links
// it in-process to hostexec, which keeps its records under dir. A world
// ensured without a root works in the user's home directory.
func localMachine(dir string) func(context.Context, *machineapp.Service, kernel.OwnerID, string) (io.Closer, error) {
	return func(ctx context.Context, svc *machineapp.Service, owner kernel.OwnerID, install string) (io.Closer, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		x, err := hostexec.New(hostexec.Config{Dir: dir, Root: home, Env: userEnv(os.Environ())})
		if err != nil {
			return nil, err
		}
		l, err := inproc.Start(ctx, svc, x, owner, machinedomain.InstallID(install), metadata())
		if err != nil {
			x.Close()
			return nil, err
		}
		return &localLink{link: l, exec: x}, nil
	}
}

func metadata() machinedomain.Metadata {
	host, _ := os.Hostname() // display only; empty when unreadable
	return machinedomain.Metadata{DisplayName: host, Hostname: host, OS: runtime.GOOS}
}

// localLink closes the link before the executor it feeds.
type localLink struct {
	link *inproc.Link
	exec *hostexec.Executor
}

func (l *localLink) Close() error {
	err := l.link.Close(context.Background())
	l.exec.Close()
	return err
}
