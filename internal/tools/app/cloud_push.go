package app

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// pushDir is cloud_push's cloud destination: dest read as cloudPrefix
// reads it, or with none given the name domain.PushDest takes from src,
// which is an environment file's name, never a reference.
func pushDir(src, dest string) (filesdomain.Path, error) {
	if dest != "" {
		return cloudPrefix(dest)
	}
	return filesdomain.ParseDir(domain.PushDest(src))
}

// push copies the world's file or folder at src to the cloud at dest
// (default: src with /cloud/ taken off), skipping files already there.
func (x *transfer) push(src, dest string) (PushOutput, error) {
	if !domain.SafeCloudPath(src) {
		return PushOutput{}, domain.UnsafePathError(src)
	}
	destDir, err := pushDir(src, dest)
	if err != nil {
		return PushOutput{}, err
	}
	cloudDest := destDir.String()
	t, err := x.resolve(src)
	if err != nil {
		return PushOutput{}, err
	}
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, t.Path); err != nil {
		return PushOutput{}, err
	}
	st, err := x.fs.Stat(x.ctx, t)
	if err != nil {
		return PushOutput{}, fmt.Errorf("stat %s: %w", src, err)
	}
	if !st.IsDir && destDir.IsRoot() {
		return PushOutput{}, fmt.Errorf("%w: a file needs a cloud path", filesdomain.ErrInvalidPath)
	}
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, destDir.String()); err != nil {
		return PushOutput{}, err
	}
	remotes := map[string]filesdomain.EntryView{}
	err = x.d.Space.Walk(x.ctx, x.sc.Owner, destDir, func(e filesdomain.EntryView) error {
		if st.IsDir != (e.Path == destDir) {
			remotes[e.Path.String()] = e
		}
		return nil
	})
	if err != nil {
		return PushOutput{}, fmt.Errorf("list cloud files: %w", err)
	}
	tr, streams := x.fs.(execenv.Trees)
	if streams {
		err = x.streamPush(tr, t, st, cloudDest, remotes)
	}
	if !streams || errors.Is(err, execenv.ErrUnsupported) {
		err = x.batchPush(t, st, cloudDest, remotes)
	}
	if err != nil {
		return PushOutput{}, err
	}
	s := &x.stats
	return PushOutput{CloudPath: cloudDest, New: s.added, Updated: s.updated, Unchanged: s.unchanged,
		Details: domain.TransferDetails(s.details, len(s.details))}, nil
}

// cloudPath is the cloud path of rel below dest.
func cloudPath(dest, rel string) (filesdomain.Path, error) {
	return filesdomain.ParsePath(domain.JoinCloud(dest, rel))
}

// put uploads data to the cloud path p, recording it.
func (x *transfer) put(ctx context.Context, p filesdomain.Path, name string, data []byte, update bool) error {
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, p.String()); err != nil {
		return err
	}
	check := x.sc.PathPolicy.CheckCommitFunc(toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: p.String()})
	if _, err := x.d.Space.Put(ctx, x.sc.Owner, p, data, domain.UploadMediaType(name, data), check); err != nil {
		return fmt.Errorf("upload %s: %w", p, err)
	}
	x.stats.record(update, p.String())
	x.progress.add(1, int64(len(data)))
	return nil
}

// pushProgress sizes a push up front: the archive reveals its entries only
// as they come, so a folder takes one metadata-only listing more.
func (x *transfer) pushProgress(t execenv.Target, st execenv.Info) {
	if !st.IsDir {
		x.progress = newProgress(x.sc, x.d.Clock, 1, st.Size)
		return
	}
	locals, truncated, err := x.walkLocal(t, 0, false)
	if err != nil || truncated {
		x.progress = newProgress(x.sc, x.d.Clock, 0, 0)
		return
	}
	var bytes int64
	for _, l := range locals {
		bytes += l.size
	}
	x.progress = newProgress(x.sc, x.d.Clock, len(locals), bytes)
}

// streamPush reads src as one tar archive and uploads the files whose
// content differs from the cloud. Symbolic links, devices and entries
// that leave the root are skipped; a hard link is uploaded as a copy of
// its target.
func (x *transfer) streamPush(tr execenv.Trees, t execenv.Target, st execenv.Info, dest string,
	remotes map[string]filesdomain.EntryView) error {
	rc, err := tr.Archive(x.ctx, t)
	if errors.Is(err, execenv.ErrUnsupported) {
		return err
	}
	if err != nil {
		return fmt.Errorf("copy from environment: %w", err)
	}
	defer rc.Close()
	x.pushProgress(t, st)
	defer x.progress.finish()
	type seenFile struct {
		path filesdomain.Path
		size int64
		sum  [sha256.Size]byte
	}
	seen := map[string]seenFile{}
	var links []struct {
		path   filesdomain.Path
		target string
	}
	sem := semaphore.NewWeighted(domain.BulkMemory)
	g, gctx := errgroup.WithContext(x.ctx)
	g.SetLimit(domain.BulkConcurrency)
	readErr := func() error {
		r := tar.NewReader(rc)
		for {
			hdr, err := r.Next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return fmt.Errorf("read archive: %w", err)
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeLink {
				continue // directories, symbolic links, devices
			}
			rel, ok := domain.ArchiveRel(hdr.Name, st.IsDir)
			if !ok {
				continue
			}
			p, err := cloudPath(dest, rel)
			if err != nil {
				return fmt.Errorf("upload %s: %w", domain.JoinCloud(dest, rel), err)
			}
			if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, p.String()); err != nil {
				return err
			}
			if hdr.Typeflag == tar.TypeLink {
				links = append(links, struct {
					path   filesdomain.Path
					target string
				}{p, hdr.Linkname})
				continue
			}
			if x.tooLarge(hdr.Size) {
				return domain.FileTooLargeTransfer(hdr.Name, hdr.Size, x.d.MaxFileSize)
			}
			w := domain.MemWeight(hdr.Size)
			if sem.Acquire(gctx, w) != nil {
				return nil // an upload failed; Wait reports it
			}
			data := make([]byte, hdr.Size)
			if _, err := io.ReadFull(r, data); err != nil {
				sem.Release(w)
				return fmt.Errorf("read %s: %w", hdr.Name, err)
			}
			sum := sha256.Sum256(data)
			seen[hdr.Name] = seenFile{path: p, size: hdr.Size, sum: sum}
			remote, exists := remotes[p.String()]
			if exists && remote.Size == hdr.Size && remote.Hash == filesdomain.ContentHash(sum) {
				sem.Release(w)
				x.stats.same()
				x.progress.add(1, hdr.Size)
			} else {
				name := hdr.Name
				safeGo(g, func() error {
					defer sem.Release(w)
					return x.put(gctx, p, path.Base(name), data, exists)
				})
			}
			if !st.IsDir {
				return nil
			}
		}
	}()
	uploadErr := g.Wait()
	if readErr != nil {
		return readErr
	}
	if uploadErr != nil {
		return uploadErr
	}
	lg, lctx := errgroup.WithContext(x.ctx)
	lg.SetLimit(domain.BulkConcurrency)
	for _, l := range links {
		src, ok := seen[l.target]
		if !ok {
			continue // the target is outside the archive or was skipped
		}
		remote, exists := remotes[l.path.String()]
		if exists && remote.Size == src.size && remote.Hash == filesdomain.ContentHash(src.sum) {
			x.stats.same()
			x.progress.add(1, src.size)
			continue
		}
		safeGo(lg, func() error {
			data, err := x.readRemote(lctx, src.path)
			if err != nil {
				return fmt.Errorf("read link target %s: %w", src.path, err)
			}
			return x.put(lctx, l.path, path.Base(l.path.String()), data, exists)
		})
	}
	return lg.Wait()
}

// uploadItem is a file of the world to upload to path.
type uploadItem struct {
	local localFile
	path  filesdomain.Path
}

func uploadSize(it uploadItem) int64 { return it.local.size }

// batchReadMaxFile caps the file size batched through execenv.BatchReader.
// Larger files fit at most one per 1 MiB daemon reply and stay on the
// concurrent per-file readLocal path.
const batchReadMaxFile = 512 << 10

// batchPush reads the world's files a batch at a time and uploads those
// whose content differs. A file over the size limit, or any failure, fails
// the push.
func (x *transfer) batchPush(t execenv.Target, st execenv.Info, dest string, remotes map[string]filesdomain.EntryView) error {
	locals := map[string]localFile{"": {t: t, size: st.Size}}
	if st.IsDir {
		hashUpTo := int64(0)
		if len(remotes) > 0 {
			hashUpTo = x.hashLimit()
		}
		var truncated bool
		var err error
		if locals, truncated, err = x.walkLocal(t, hashUpTo, true); err != nil {
			return err
		}
		if truncated {
			return fmt.Errorf("list local files: %w", errListTooLarge)
		}
	}
	var items []uploadItem
	var total, same int64
	for _, rel := range sortedRels(locals) {
		l := locals[rel]
		if x.tooLarge(l.size) {
			return domain.FileTooLargeTransfer(l.t.DisplayPath, l.size, x.d.MaxFileSize)
		}
		p, err := cloudPath(dest, rel)
		if err != nil {
			return fmt.Errorf("upload %s: %w", domain.JoinCloud(dest, rel), err)
		}
		if err := x.sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, p.String()); err != nil {
			return err
		}
		total += l.size
		if remote, exists := remotes[p.String()]; exists && l.sum != nil && l.size == remote.Size && bytes.Equal(l.sum, remote.Hash[:]) {
			x.stats.same()
			same += l.size
			continue
		}
		items = append(items, uploadItem{local: l, path: p})
	}
	if len(locals) == 0 {
		return nil
	}
	x.progress = newProgress(x.sc, x.d.Clock, len(locals), total)
	x.progress.add(x.stats.unchanged, same)
	defer x.progress.finish()
	if len(items) == 0 {
		return nil
	}
	uploadData := func(ctx context.Context, it uploadItem, data []byte) error {
		if x.tooLarge(int64(len(data))) {
			return domain.FileTooLargeTransfer(it.local.t.DisplayPath, int64(len(data)), x.d.MaxFileSize)
		}
		remote, exists := remotes[it.path.String()]
		if exists && remote.Size == int64(len(data)) && remote.Hash == filesdomain.HashOf(data) {
			x.stats.same()
			x.progress.add(1, int64(len(data)))
			return nil
		}
		return x.put(ctx, it.path, path.Base(it.local.t.Path), data, exists)
	}
	br, hasBatch := x.fs.(execenv.BatchReader)
	return runBatches(x.ctx, domain.SplitBatches(items, uploadSize), uploadSize, func(ctx context.Context, batch []uploadItem) error {
		var (
			small []uploadItem
			rest  []uploadItem
		)
		if hasBatch {
			for _, it := range batch {
				if it.local.size <= batchReadMaxFile {
					small = append(small, it)
				} else {
					rest = append(rest, it)
				}
			}
			if len(small) < 2 {
				rest = batch
				small = nil
			}
		} else {
			rest = batch
		}
		var smallData [][]byte
		if len(small) > 0 {
			targets := make([]execenv.Target, len(small))
			for i, it := range small {
				targets[i] = it.local.t
			}
			var err error
			smallData, err = br.ReadFiles(ctx, targets)
			if err != nil {
				return fmt.Errorf("read local files: %w", err)
			}
		}
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(domain.BulkConcurrency / domain.BatchConcurrency)
		for i, it := range small {
			data := smallData[i]
			safeGo(g, func() error { return uploadData(gctx, it, data) })
		}
		for _, it := range rest {
			safeGo(g, func() error {
				data, err := x.readLocal(gctx, it.local.t)
				if err != nil {
					return err
				}
				return uploadData(gctx, it, data)
			})
		}
		return g.Wait()
	})
}
