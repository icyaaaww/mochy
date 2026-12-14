package app

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/resourceuri"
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
// folder, into dest (default /cloud), or streams a conversation attachment
// (attachment:/<node_id>/<n>) into dest (default /attachments).
func (x *transfer) pull(src, dest string) (PullOutput, error) {
	if resourceuri.HasAttachmentPrefix(src) {
		parsed, err := resourceuri.Parse(src)
		if err != nil {
			return PullOutput{}, err
		}
		return x.pullAttachment(src, parsed.Attachment, dest)
	}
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
	root, err := x.resolve(dest)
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
			x.skip(x.ctx, r, r.entry.Size, fmt.Errorf("%w: %d > %d", filesdomain.ErrTooLarge, r.entry.Size, x.d.MaxFileSize))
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

// listed walks root with hashes up to the transfer size limit, rejecting a
// truncated listing so diffing never treats omitted files as absent, and
// returns the world's Trees interface when it supports tar streaming.
func (x *transfer) listed(root execenv.Target) (map[string]localFile, execenv.Trees, error) {
	locals, truncated, err := x.walkLocal(root, x.hashLimit(), true)
	if err != nil {
		return nil, nil, err
	}
	if truncated {
		return nil, nil, fmt.Errorf("list local files: %w", errListTooLarge)
	}
	tr, _ := x.fs.(execenv.Trees)
	return locals, tr, nil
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

// skip counts and logs an oversized or unreadable cloud file. A canceled
// transfer fails as a whole, without counting interrupted reads as bad files.
func (x *transfer) skip(ctx context.Context, it pullItem, size int64, err error) {
	if ctx.Err() != nil {
		return
	}
	slog.WarnContext(ctx, "tools: cloud_pull skipped a file", "owner", x.sc.Owner, "path", it.entry.Path, "err", err)
	x.stats.fail()
	x.progress.add(1, size)
}

type fetched struct {
	item   pullItem
	data   []byte
	weight int64
}

// streamPull writes cloud items into root as one tar stream. Small files in a
// multi-file pull are prefetched concurrently within BulkMemory; single-file
// pulls and large files (> BulkMemory/4) stream directly from Space.Read into
// the tar pipe with O(1) memory. A file that cannot be read before its tar
// header is written is counted and skipped; a failed extraction fails the pull.
func (x *transfer) streamPull(tr execenv.Trees, root execenv.Target, dest string, items []pullItem) error {
	var written []pullItem
	err := x.extractArchive(tr, root, "write archive", func(ctx context.Context, tw *tar.Writer) error {
		var err error
		written, err = x.writePull(ctx, tw, items)
		return err
	})
	if err != nil {
		return err
	}
	for _, it := range written {
		x.stats.record(it.update, path.Join(dest, it.rel))
	}
	return nil
}

// extractArchive couples the writer and extractor. The first error cancels
// its peer; its cause survives the resulting pipe or context error.
func (x *transfer) extractArchive(tr execenv.Trees, root execenv.Target, action string, write func(context.Context, *tar.Writer) error) error {
	ctx, cancel := context.WithCancelCause(x.ctx)
	defer cancel(nil)
	pr, pw := io.Pipe()
	defer pw.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := recovered(func() error { return tr.Extract(ctx, root, pr) })
		if err != nil {
			cancel(fmt.Errorf("copy into environment: %w", err))
		}
		pr.CloseWithError(err)
	}()
	tw := tar.NewWriter(pw)
	err := write(ctx, tw)
	if err == nil {
		err = tw.Close()
	}
	if err != nil {
		cancel(fmt.Errorf("%s: %w", action, err))
	}
	pw.CloseWithError(err)
	<-done
	// The tool runtime classifies an explicit stop by context.Canceled
	// even when its caller supplied a more specific cancellation cause.
	if err := x.ctx.Err(); err != nil {
		return err
	}
	return context.Cause(ctx)
}

func (x *transfer) writePull(ctx context.Context, tw *tar.Writer, items []pullItem) ([]pullItem, error) {
	const streamDirectThreshold = domain.BulkMemory / 4
	var small, large []pullItem
	if len(items) == 1 {
		large = items
	} else {
		for _, it := range items {
			if it.entry.Size > streamDirectThreshold {
				large = append(large, it)
			} else {
				small = append(small, it)
			}
		}
	}
	now := x.d.Clock.Now()
	var written []pullItem
	var writeErr error
	if len(small) > 0 {
		var prefetchErr error
		sem := semaphore.NewWeighted(domain.BulkMemory)
		results := make(chan fetched)
		// A reader that panics never releases its weight; the group's
		// context ending with it keeps the producer from waiting forever.
		readCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		readers, rctx := errgroup.WithContext(readCtx)
		readers.SetLimit(domain.BulkConcurrency)
		go func() {
			defer close(results)
			for _, it := range small {
				w := domain.MemWeight(it.entry.Size)
				if sem.Acquire(rctx, w) != nil {
					break
				}
				safeGo(readers, func() error {
					data, err := x.readRemote(rctx, it.entry.Path)
					if err != nil {
						sem.Release(w)
						x.skip(rctx, it, it.entry.Size, err)
						return nil
					}
					select {
					case results <- fetched{item: it, data: data, weight: w}:
					case <-rctx.Done():
						sem.Release(w)
					}
					return nil
				})
			}
			prefetchErr = readers.Wait()
		}()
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
			writeErr = prefetchErr
		}
	}
	for _, it := range large {
		if writeErr != nil || ctx.Err() != nil {
			break
		}
		ev, rc, err := x.d.Space.Read(ctx, x.sc.Owner, it.entry.Path, 0, -1)
		if err != nil {
			x.skip(ctx, it, it.entry.Size, err)
			continue
		}
		sz := ev.Size
		if sz == 0 && it.entry.Size > 0 {
			sz = it.entry.Size
		}
		if x.tooLarge(sz) {
			rc.Close()
			x.skip(ctx, it, sz, fmt.Errorf("%w: %d > %d", filesdomain.ErrTooLarge, sz, x.d.MaxFileSize))
			continue
		}
		writeErr = writeTarEntry(tw, it.rel, sz, now, rc)
		closeErr := rc.Close()
		if writeErr == nil && closeErr != nil {
			writeErr = closeErr
		}
		if writeErr == nil {
			written = append(written, it)
			x.progress.add(1, sz)
		} else {
			return nil, fmt.Errorf("%s: %w", it.entry.Path, writeErr)
		}
	}
	return written, writeErr
}

// writeTarEntry streams exactly expectedSize bytes from rc into tw under name.
// tar.Writer enforces the upper bound (returning tar.ErrWriteTooLong if rc
// yields more bytes) and copied != expectedSize catches truncated streams.
func writeTarEntry(tw *tar.Writer, name string, expectedSize int64, modTime time.Time, rc io.Reader) error {
	if expectedSize < 0 {
		return fmt.Errorf("stream size unknown")
	}
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Size:     expectedSize,
		Mode:     0o644,
		Typeflag: tar.TypeReg,
		ModTime:  modTime,
	}); err != nil {
		return err
	}
	copied, err := io.Copy(tw, rc)
	if err != nil {
		return err
	}
	if copied != expectedSize {
		return io.ErrUnexpectedEOF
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
		readers, rctx := errgroup.WithContext(ctx)
		readers.SetLimit(domain.BulkConcurrency / domain.BatchConcurrency)
		for i, it := range batch {
			safeGo(readers, func() error {
				b, err := x.readRemote(rctx, it.entry.Path)
				if err != nil {
					x.skip(rctx, it, it.entry.Size, err)
					return nil
				}
				data[i], got[i] = b, true
				return nil
			})
		}
		if err := readers.Wait(); err != nil {
			return err
		}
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
		safeGo(g, func() error {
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

// pullAttachment resolves attachment:/<node_id>/<n> on the caller's branch
// (tracing scaled image copies back to their lossless original) and writes it
// into dest (default /attachments) at a reference-scoped path. Metadata checks,
// path policy, and single-node deduplication run before opening the object
// stream; worlds with execenv.Trees receive a direct tar stream with O(1) RAM.
func (x *transfer) pullAttachment(rawURI string, ref resourceuri.AttachmentRef, dest string) (PullOutput, error) {
	if x.d.Conversation == nil || x.d.Images == nil {
		return PullOutput{}, errNoImageStore
	}
	if x.sc.Branch == "" {
		return PullOutput{}, fmt.Errorf("%s requires an active conversation branch", rawURI)
	}
	att, err := x.d.Conversation.ResolveStoredAttachment(x.ctx, x.sc.Owner, x.sc.Branch, ref.Node, ref.Index)
	switch {
	case errors.Is(err, convapp.ErrImageNotFound):
		return PullOutput{}, fmt.Errorf("%s is not a stored attachment on this conversation branch", rawURI)
	case err != nil:
		return PullOutput{}, err
	}
	meta, err := x.d.Images.Stat(x.ctx, x.sc.Owner, att.Key)
	if err != nil {
		return PullOutput{}, fmt.Errorf("stat %s: %w", rawURI, err)
	}
	if x.tooLarge(meta.Size) {
		return PullOutput{}, domain.FileTooLargeTransfer(rawURI, meta.Size, x.d.MaxFileSize)
	}
	if dest == "" {
		dest = domain.AttachmentsDir
	}
	root, err := x.resolve(dest)
	if err != nil {
		return PullOutput{}, err
	}
	name := att.Name
	if name == "" {
		name = meta.Name
	}
	mediaType := att.Mime
	if mediaType == "" {
		mediaType = meta.MediaType
	}
	fileName := attachmentFileName(ref.Index, name, mediaType)
	nodeDir := child(root, string(ref.Node))
	dst := child(nodeDir, fileName)
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, root.Path); err != nil {
		return PullOutput{}, err
	}
	if err := x.sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, dst.Path); err != nil {
		return PullOutput{}, err
	}
	if st, serr := x.fs.Stat(x.ctx, root); serr == nil && !st.IsDir {
		return PullOutput{}, fmt.Errorf("dest %q is a file; expected a directory", dest)
	} else if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
		return PullOutput{}, fmt.Errorf("stat dest %q: %w", dest, serr)
	}
	if st, serr := x.fs.Stat(x.ctx, nodeDir); serr == nil && !st.IsDir {
		return PullOutput{}, fmt.Errorf("dest %q is a file; expected a directory", nodeDir.DisplayPath)
	} else if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
		return PullOutput{}, fmt.Errorf("stat dest %q: %w", nodeDir.DisplayPath, serr)
	}
	if st, serr := x.fs.Stat(x.ctx, dst); serr == nil && st.IsDir {
		return PullOutput{}, fmt.Errorf("target %q is a directory; expected a file", dst.DisplayPath)
	} else if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
		return PullOutput{}, fmt.Errorf("stat target %q: %w", dst.DisplayPath, serr)
	}
	locals, trees, err := x.listed(nodeDir)
	if err != nil {
		return PullOutput{}, err
	}
	fullPath := path.Join(dest, string(ref.Node), fileName)
	local, exists := locals[fileName]
	if exists && meta.Hash != (filesdomain.ContentHash{}) && x.sameAs(local, filesdomain.EntryView{Size: meta.Size, Hash: meta.Hash}) {
		x.stats.same()
		out := x.pulled(dest)
		out.Details = fmt.Sprintf("unchanged: %s (%s)", fullPath, formatBytes(meta.Size))
		return out, nil
	}
	openMeta, rc, err := x.d.Images.Open(x.ctx, x.sc.Owner, att.Key)
	if err != nil {
		return PullOutput{}, fmt.Errorf("open %s: %w", rawURI, err)
	}
	defer rc.Close()

	size := openMeta.Size
	if size == 0 && meta.Size > 0 {
		size = meta.Size
	}
	if x.tooLarge(size) {
		return PullOutput{}, domain.FileTooLargeTransfer(rawURI, size, x.d.MaxFileSize)
	}
	x.progress = newProgress(x.sc, x.d.Clock, 1, size)
	defer x.progress.finish()

	var written int64
	if trees != nil {
		written, err = x.streamAttachmentTar(trees, nodeDir, fileName, size, rc)
	} else {
		written, err = x.writeAttachmentFile(dst, size, rc)
	}
	if err != nil {
		return PullOutput{}, err
	}
	x.progress.add(1, written)
	x.stats.record(exists, fmt.Sprintf("%s (%s)", fullPath, formatBytes(written)))
	return x.pulled(dest), nil
}

// streamAttachmentTar streams rc into dir/fileName as a single-entry tar
// archive without buffering the attachment in memory.
func (x *transfer) streamAttachmentTar(tr execenv.Trees, dir execenv.Target, fileName string, expectedSize int64, rc io.Reader) (int64, error) {
	if expectedSize < 0 {
		return 0, fmt.Errorf("attachment size unknown for streaming extraction")
	}
	err := x.extractArchive(tr, dir, "stream attachment", func(_ context.Context, tw *tar.Writer) error {
		return writeTarEntry(tw, fileName, expectedSize, x.d.Clock.Now(), rc)
	})
	if err != nil {
		return 0, err
	}
	return expectedSize, nil
}

func (x *transfer) writeAttachmentFile(dst execenv.Target, expectedSize int64, rc io.Reader) (int64, error) {
	limit := x.d.MaxFileSize
	if limit <= 0 {
		limit = 1<<63 - 2
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return 0, fmt.Errorf("read attachment: %w", err)
	}
	if int64(len(data)) > limit {
		return 0, domain.FileTooLargeTransfer(dst.DisplayPath, int64(len(data)), x.d.MaxFileSize)
	}
	if expectedSize >= 0 && int64(len(data)) != expectedSize {
		return 0, fmt.Errorf("attachment size mismatch: got %d, expected %d", len(data), expectedSize)
	}
	if _, err := x.fs.Write(x.ctx, dst, data, execenv.Any()); err != nil {
		return 0, fmt.Errorf("write %s: %w", dst.DisplayPath, err)
	}
	return int64(len(data)), nil
}

const (
	maxAttachmentFilenameBytes = 200
	maxAttachmentExtBytes      = 16
)

// attachmentFileName formats "<index>-<safeName>" bounded to 200 UTF-8 bytes
// (safely under ext4/APFS/NTFS 255-byte single-component limits).
func attachmentFileName(index int, rawName, mediaType string) string {
	prefix := fmt.Sprintf("%d-", index)
	clean := safeAttachmentFilename(rawName, mediaType)
	ext := path.Ext(clean)
	if len(ext) > maxAttachmentExtBytes {
		ext = ""
	}
	stem := strings.TrimSuffix(clean, ext)
	maxStem := max(maxAttachmentFilenameBytes-len(prefix)-len(ext), 1)
	if len(stem) > maxStem {
		stem = truncateUTF8Bytes(stem, maxStem)
		stem = strings.TrimRight(stem, " .")
		if stem == "" {
			stem = "a"
		}
	}
	return prefix + stem + ext
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for _, r := range s {
		rl := utf8.RuneLen(r)
		if n+rl > maxBytes {
			break
		}
		n += rl
	}
	return s[:n]
}

func safeAttachmentFilename(rawName, mediaType string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(rawName), "\\", "/"))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(strings.TrimSpace(b.String()), ".")
	if clean == "" || clean == "_" {
		clean = "attachment" + extForMIME(mediaType)
	}
	if isWindowsReservedName(clean) {
		clean = "_" + clean
	}
	if ext := path.Ext(clean); ext == "" {
		if inferred := extForMIME(mediaType); inferred != "" {
			clean += inferred
		}
	}
	return clean
}

func extForMIME(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	default:
		if exts, err := mime.ExtensionsByType(mediaType); err == nil && len(exts) > 0 {
			return exts[0]
		}
		return ""
	}
}

func isWindowsReservedName(name string) bool {
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}
