package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
)

// Deps are what the memory use cases run on.
type Deps struct {
	DB      store.DB
	Bind    Binder
	Work    *workapp.Queue
	Cloud   Cloud
	Sources Sources
	Models  Models
	Clock   kernel.Clock
	Log     *slog.Logger
}

// Service is memory in one process; it exists only where memory is on.
// Every operation runs on the shared store, so any process serves any
// owner.
type Service struct {
	cfg domain.Config
	d   Deps
	tx  txRepos
}

// New is the memory service of cfg, which must have Enabled.
func New(cfg domain.Config, d Deps) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{cfg: cfg, d: d, tx: txRepos{d.DB, d.Bind}}
}

// Config is the deployment's memory configuration.
func (s *Service) Config() domain.Config { return s.cfg }

func (s *Service) now() int64 { return s.d.Clock.Now().Unix() }

// inTx runs fn in a Tx holding o's user lock.
func (s *Service) inTx(ctx context.Context, o kernel.OwnerID, fn func(tx store.Tx, r StateRepo) error, opts ...store.TxOption) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		r := s.d.Bind(tx).State
		if err := r.LockUser(o); err != nil {
			return err
		}
		return fn(tx, r)
	}, opts...)
}

// read runs fn in a Tx without the user lock.
func (s *Service) read(ctx context.Context, fn func(r StateRepo) error) error {
	return s.tx.do(ctx, func(r Repos) error { return fn(r.State) })
}

// cloudFiles is the owner's memory root as domain.Files.
type cloudFiles struct {
	c Cloud
	o kernel.OwnerID
}

// Files is o's memory root in its cloud space.
func (s *Service) Files(o kernel.OwnerID) domain.Files { return cloudFiles{s.d.Cloud, o} }

func (f cloudFiles) Read(ctx context.Context, p string) ([]byte, error) {
	p, err := domain.ScopedPath(p)
	if err != nil {
		return nil, err
	}
	b, _, err := f.c.Read(ctx, f.o, p)
	return b, err
}

func (f cloudFiles) List(ctx context.Context, p string) ([]domain.Entry, error) {
	p, err := domain.ScopedPath(p)
	if err != nil {
		return nil, err
	}
	all, err := f.c.List(ctx, f.o)
	if err != nil {
		return nil, err
	}
	if _, ok := all[p]; ok && p != "" {
		return []domain.Entry{{Path: p, Type: "file"}}, nil
	}
	prefix := ""
	if p != "" {
		prefix = p + "/"
	}
	seen := map[string]string{}
	for key := range all {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		name, deeper, dir := strings.Cut(rest, "/")
		if strings.HasPrefix(name, ".") || deeper == "" && dir {
			continue
		}
		kind := "file"
		if dir {
			kind = "directory"
		}
		seen[path.Join(p, name)] = kind
	}
	if len(seen) == 0 && p != "" {
		return nil, fmt.Errorf("list %s: %w", p, fs.ErrNotExist)
	}
	out := []domain.Entry{}
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		out = append(out, domain.Entry{Path: k, Type: seen[k]})
	}
	return out, nil
}

func (f cloudFiles) Create(ctx context.Context, p string, data []byte) error {
	p, err := domain.ScopedPath(p)
	if err != nil {
		return err
	}
	err = f.c.Write(ctx, f.o, p, data, "")
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("ad-hoc note already exists: %w", fs.ErrExist)
	}
	return err
}

// Backend is the memory tools over o's memory root.
func (s *Service) Backend(o kernel.OwnerID) domain.Backend { return domain.Backend{Files: s.Files(o)} }

// Readiness is whether o's memory is ready: a valid summary and one
// consolidation of at least minimum sources.
func (s *Service) Readiness(ctx context.Context, o kernel.OwnerID, minimum int) (domain.Readiness, error) {
	var out domain.Readiness
	summary, _, err := s.d.Cloud.Read(ctx, o, domain.SummaryFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	out.ValidSummary = domain.ValidSummary(string(summary))
	err = s.read(ctx, func(r StateRepo) (err error) {
		out.MaxThreadCount, err = r.MaxThreadCount(o)
		return err
	})
	out.Ready = out.ValidSummary && out.MaxThreadCount >= minimum
	return out, err
}

// RecordUsage counts the sources a reply cites, whatever the run's use of
// memory, as upstream does while its state store is available.
func (s *Service) RecordUsage(ctx context.Context, o kernel.OwnerID, text string) error {
	ids := domain.CitationThreadIDs(text)
	if len(ids) == 0 {
		return nil
	}
	return s.inTx(ctx, o, func(_ store.Tx, r StateRepo) error { return r.RecordUsage(o, ids, s.now()) })
}

// emptyRoot deletes every file of o's memory root. Repeating it after a
// partial run completes it.
func (s *Service) emptyRoot(ctx context.Context, o kernel.OwnerID) error {
	all, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	for p, token := range all {
		if err := s.d.Cloud.Delete(ctx, o, p, token); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return nil
}
