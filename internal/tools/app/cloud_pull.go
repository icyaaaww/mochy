package app

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sync"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// pullItem is a cloud file to put at rel below the pull's dest; update
// when a file is there already.
type pullItem struct {
	entry  filesdomain.EntryView
	rel    string
	update bool
}

func pullSize(it pullItem) int64 { return it.entry.Size }

// pull copies the cloud files at path, a file or everything below a
// folder, into dest (default /cloud), skipping those already there.
func (x *transfer) pull(src, dest string) (PullOutput, error) {
	if src != "" && !domain.SafeCloudPath(src) {
		return PullOutput{}, domain.UnsafePathError(src)
	}
	prefix, err := cloudPrefix(src)
	if err != nil {
		return PullOutput{}, err
	}
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, prefix.String()); err != nil {
		return PullOutput{}, err
	}
	if dest == "" {
		dest = domain.CloudDir
	}
	var remotes []pullItem
	err = x.d.Space.Walk(x.ctx, x.sc.Owner, prefix, func(e filesdomain.EntryView) error {
		if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, e.Path.String()); err != nil {
			return err
		}
		remotes = append(remotes, pullItem{entry: e, rel: domain.PullRel(prefix.String(), e.Path.String())})
		return nil
	})
	if err != nil {
		return PullOutput{}, fmt.Errorf("list cloud files: %w", err)
	}
	if len(remotes) == 0 {
		return PullOutput{Dest: dest}, nil
	}
	if err := x.worldFS(); err != nil {
		return PullOutput{}, err
	}
	root, err := x.fs.Resolve(x.ctx, dest)
	if err != nil {
		return PullOutput{}, err
	}
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, root.Path); err != nil {
		return PullOutput{}, err
	}
	for _, r := range remotes {
		if err := x.sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, child(root, r.rel).Path); err != nil {
			return PullOutput{}, err
		}
	}
	locals, trees, err := x.listed(root)
	if err != nil {
		return PullOutput{}, err
	}
	var todo []pullItem
	var total, same int64
	for _, r := range remotes {
		total += r.entry.Size
		l, ok := locals[r.rel]
		if ok && x.sameAs(l, r.entry) {
			x.stats.same()
			same += r.entry.Size
			continue
		}
		r.update = ok
		todo = append(todo, r)
	}
	if len(todo) == 0 {
		return x.pulled(dest), nil
	}
	x.progress = newProgress(x.sc, x.d.Clock, len(remotes), total)
	x.progress.add(x.stats.unchanged, same)
	defer x.progress.finish()
	var items []pullItem
	for _, r := range todo {
		if x.tooLarge(r.entry.Size) {
			x.stats.fail()
			x.progress.add(1, r.entry.Size)
			continue
		}
		items = append(items, r)
	}
	if trees != nil {
		err = x.streamPull(trees, root, dest, items)
	} else {
		err = x.batchPull(root, dest, items)
	}
	if err != nil {
		return PullOutput{}, err
	}
	return x.pulled(dest), nil
}

// listed is list, and the world's Trees when its listing came through it.
func (x *transfer) listed(root execenv.Target) (map[string]localFile, execenv.Trees, error) {
	if tr, ok := x.fs.(execenv.Trees); ok {
		files, err := tr.Walk(x.ctx, root)
		if err == nil {
			out := make(map[string]localFile, len(files))
			for _, f := range files {
				out[f.Rel] = localFile{t: child(root, f.Rel), size: f.Size, sum: f.SHA256}
			}
			return out, tr, nil
		}
		if !errors.Is(err, execenv.ErrUnsupported) {
			return nil, nil, fmt.Errorf("list local files: %w", err)
		}
	}
	locals, err := x.walkDirs(root)
	return locals, nil, err
}

// pulled is the pull's result, with the sandbox the call made, if any.
func (x *transfer) pulled(dest string) PullOutput {
	s := &x.stats
	out := PullOutput{Dest: dest, New: s.added, Updated: s.updated, Unchanged: s.unchanged, Errors: s.errors,
		Details: domain.TransferDetails(s.details, s.added+s.updated)}
	if cw, ok := x.sc.World.(createdWorld); ok {
		if c := cw.Created(); c != nil {
			out.CreatedEnvID = c.ID
			out.CreatedEnvInfo = domain.CreatedEnv{ID: c.ID, WorkDir: c.WorkDir, Image: c.Image}.Info()
		}
	}
	return out
}

type fetched struct {
	item   pullItem
	data   []byte
	weight int64
}

// streamPull reads the items concurrently and writes them into root as one
// tar stream. A file that cannot be read is counted and skipped; a failed
// extraction fails the pull.
func (x *transfer) streamPull(tr execenv.Trees, root execenv.Target, dest string, items []pullItem) error {
	ctx, cancel := context.WithCancel(x.ctx)
	defer cancel()
	pr, pw := io.Pipe()
	copyErr := make(chan error, 1)
	go func() {
		err := tr.Extract(ctx, root, pr)
		pr.CloseWithError(err) // unblock the writer when extraction stops early
		copyErr <- err
	}()
	sem := semaphore.NewWeighted(domain.BulkMemory)
	results := make(chan fetched)
	go func() {
		defer close(results)
		var wg sync.WaitGroup
		slots := make(chan struct{}, domain.BulkConcurrency)
		for _, it := range items {
			w := domain.MemWeight(it.entry.Size)
			if sem.Acquire(ctx, w) != nil {
				break
			}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				data, err := x.readRemote(ctx, it.entry.Path)
				if err != nil {
					sem.Release(w)
					x.stats.fail()
					x.progress.add(1, it.entry.Size)
					return
				}
				select {
				case results <- fetched{item: it, data: data, weight: w}:
				case <-ctx.Done():
					sem.Release(w)
				}
			})
		}
		wg.Wait()
	}()
	tw := tar.NewWriter(pw)
	now := x.d.Clock.Now()
	var written []pullItem
	var writeErr error
	for f := range results {
		if writeErr == nil {
			writeErr = tw.WriteHeader(&tar.Header{Name: f.item.rel, Size: int64(len(f.data)), Mode: 0o644,
				Typeflag: tar.TypeReg, ModTime: now})
			if writeErr == nil {
				_, writeErr = tw.Write(f.data)
			}
			if writeErr == nil {
				written = append(written, f.item)
				x.progress.add(1, int64(len(f.data)))
			} else {
				cancel() // the archive is broken; stop reading
			}
		}
		sem.Release(f.weight)
	}
	if writeErr == nil {
		writeErr = tw.Close()
	}
	pw.CloseWithError(writeErr)
	if err := <-copyErr; err != nil {
		return fmt.Errorf("copy into environment: %w", err)
	}
	if writeErr != nil {
		return fmt.Errorf("write archive: %w", writeErr)
	}
	if err := x.ctx.Err(); err != nil {
		return err
	}
	for _, it := range written {
		x.stats.record(it.update, path.Join(dest, it.rel))
	}
	return nil
}

// batchPull reads the items and writes them into root a batch at a time;
// writing creates the parent directories. A file that cannot be read is
// counted and skipped, a failed write fails the pull.
func (x *transfer) batchPull(root execenv.Target, dest string, items []pullItem) error {
	return runBatches(x.ctx, domain.SplitBatches(items, pullSize), pullSize, func(ctx context.Context, batch []pullItem) error {
		data := make([][]byte, len(batch))
		got := make([]bool, len(batch))
		var wg sync.WaitGroup
		slots := make(chan struct{}, domain.BulkConcurrency/domain.BatchConcurrency)
		for i, it := range batch {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				b, err := x.readRemote(ctx, it.entry.Path)
				if err != nil {
					x.stats.fail()
					x.progress.add(1, it.entry.Size)
					return
				}
				data[i], got[i] = b, true
			})
		}
		wg.Wait()
		for i, it := range batch {
			if !got[i] {
				continue
			}
			if _, err := x.fs.Write(ctx, child(root, it.rel), data[i], execenv.Any()); err != nil {
				return fmt.Errorf("write into %s: %w", dest, err)
			}
			x.stats.record(it.update, path.Join(dest, it.rel))
			x.progress.add(1, int64(len(data[i])))
		}
		return nil
	})
}

// runBatches runs do for each batch, BatchConcurrency at a time, holding
// the batch's bytes against the bulk memory budget. The first error
// cancels the rest.
func runBatches[T any](ctx context.Context, batches [][]T, size func(T) int64, do func(context.Context, []T) error) error {
	sem := semaphore.NewWeighted(domain.BulkMemory)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(domain.BatchConcurrency)
	for _, b := range batches {
		var w int64
		for _, it := range b {
			w += size(it)
		}
		w = domain.MemWeight(w)
		if sem.Acquire(gctx, w) != nil {
			break // a batch failed or ctx ended; Wait reports it
		}
		g.Go(func() error {
			defer sem.Release(w)
			return do(gctx, b)
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}

// sortedRels are the keys of m in order, so batches are stable.
func sortedRels[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
