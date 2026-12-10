//go:build darwin || linux

package hostexec_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// Port of 910e189 cmd/mochy/ops_test.go TestReadFile: regular files read,
// a symlink is followed, anything else is refused at once.
func TestReadFile(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	read := func(p string) hostexec.FSReadRes {
		var res hostexec.FSReadRes
		h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: p, Max: 100}, &res)
		return res
	}
	_ = os.WriteFile(filepath.Join(root, "ok"), []byte("0123456789"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "empty"), nil, 0o644)
	_ = os.Symlink(filepath.Join(root, "ok"), filepath.Join(root, "link"))
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := read("ok"); string(r.Data) != "0123456789" || r.Version == "" {
		t.Fatalf("ok = %+v", r)
	}
	if r := read("empty"); len(r.Data) != 0 || r.Version == "" {
		t.Fatalf("empty = %+v", r)
	}
	if r := read("link"); string(r.Data) != "0123456789" || r.Version != read("ok").Version {
		t.Fatalf("symlink = %+v", r)
	}
	for _, tc := range []struct{ path, code string }{
		{"missing", hostexec.CodeNotExist},
		{".", hostexec.CodeInvalid},
		{"fifo", hostexec.CodeInvalid}, // would block forever in open or read
		{"/dev/null", hostexec.CodeInvalid},
	} {
		if got := h.refused(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: tc.path, Max: 10}); got != tc.code {
			t.Errorf("%s = %q, want %q", tc.path, got, tc.code)
		}
	}
}

// After 910e189 TestReadFiles_PacksAndSplitsWithinBudget: one fs.read is
// capped, resumes from its offset at the whole file's version and ends with
// an empty read; an offset past the end reads nothing.
func TestReadFileSplitsAndResumes(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	data := bytes.Repeat([]byte("0123456789abcdef"), 20<<10) // 320KiB
	_ = os.WriteFile(filepath.Join(root, "big"), data, 0o644)
	var got []byte
	var v string
	for off := int64(0); ; {
		var r hostexec.FSReadRes
		h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "big", Off: off, Max: 1 << 20}, &r)
		if v != "" && r.Version != v {
			t.Fatalf("version moved from %q to %q", v, r.Version)
		}
		v = r.Version
		if len(r.Data) == 0 {
			break
		}
		if len(r.Data) > 128<<10 {
			t.Fatalf("one read returned %d bytes, over the chunk", len(r.Data))
		}
		got, off = append(got, r.Data...), off+int64(len(r.Data))
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("resumed reads = %d bytes, want %d", len(got), len(data))
	}
	var past hostexec.FSReadRes
	h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "big", Off: 1 << 30, Max: 10}, &past)
	if len(past.Data) != 0 || past.Version != v {
		t.Fatalf("past the end = %+v", past)
	}
}

type triggerReader struct {
	reads   int
	onRead  func(n int)
	maxRead int
}

func (r *triggerReader) Read(p []byte) (int, error) {
	r.reads++
	if r.onRead != nil {
		r.onRead(r.reads)
	}
	if r.maxRead > 0 && r.reads > r.maxRead {
		return 0, errors.New("reader was not stopped after cancellation")
	}
	for i := range p {
		p[i] = byte(r.reads)
	}
	return len(p), nil
}

// errCtx is a context whose Err flips to a chosen error on demand so a test
// can trigger DeadlineExceeded mid-stream without sleeping.
type errCtx struct {
	context.Context
	err atomic.Pointer[error]
}

func (c *errCtx) Err() error {
	if p := c.err.Load(); p != nil {
		return *p
	}
	return c.Context.Err()
}

func TestHashReadHonorsCancel(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := &triggerReader{maxRead: 1}
		if _, _, err := hostexec.HashReadForTest(ctx, r, 0, 1024); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if r.reads != 0 {
			t.Fatalf("reads = %d, want 0", r.reads)
		}
	})
	t.Run("already timed out", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		r := &triggerReader{maxRead: 1}
		if _, _, err := hostexec.HashReadForTest(ctx, r, 0, 1024); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if r.reads != 0 {
			t.Fatalf("reads = %d, want 0", r.reads)
		}
	})
	t.Run("canceled mid-stream", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := &triggerReader{
			maxRead: 10,
			onRead: func(n int) {
				if n == 2 {
					cancel()
				}
			},
		}
		if _, _, err := hostexec.HashReadForTest(ctx, r, 0, 1024); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if r.reads != 2 {
			t.Fatalf("reads = %d, want 2 (stopped immediately after cancel)", r.reads)
		}
	})
	t.Run("deadline exceeded mid-stream", func(t *testing.T) {
		ctx := &errCtx{Context: t.Context()}
		r := &triggerReader{
			maxRead: 10,
			onRead: func(n int) {
				if n == 2 {
					e := context.DeadlineExceeded
					ctx.err.Store(&e)
				}
			},
		}
		if _, _, err := hostexec.HashReadForTest(ctx, r, 0, 1024); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if r.reads != 2 {
			t.Fatalf("reads = %d, want 2 (stopped immediately after deadline)", r.reads)
		}
	})
}

func TestFSOpsHonorContextCancel(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	path := filepath.Join(root, "f.txt")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	var st hostexec.Info
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "f.txt"}, &st)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()

	cases := []struct {
		name    string
		kind    string
		payload any
	}{
		{"stat", hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "f.txt"}},
		{"read", hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "f.txt", Off: 0, Max: 100}},
		{"write", hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: "f.txt", Data: []byte("changed"), Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: st.Version}}},
		{"remove", hostexec.OpFSRemove, hostexec.FSRemoveReq{World: w, Path: "f.txt", Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: st.Version}}},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(tc.payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.x.DispatchForTest(canceled, tc.kind, raw); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s canceled: err = %v, want context.Canceled", tc.name, err)
		}
		if _, err := h.x.DispatchForTest(expired, tc.kind, raw); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s expired: err = %v, want context.DeadlineExceeded", tc.name, err)
		}
	}
	// Neither the cancelled write nor the cancelled remove touched the file.
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "original" {
		t.Fatalf("file after canceled write/remove = %q, %v", got, err)
	}

	// End-to-end Executor.Call with an already-expired deadline ends TimedOut.
	for _, tc := range []struct {
		kind string
		req  any
	}{
		{hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "f.txt"}},
		{hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "f.txt", Off: 0, Max: 100}},
	} {
		end, _ := h.call(callID(), tc.kind, tc.req, -time.Second)
		if end.Outcome != proto.OutcomeTimedOut {
			t.Fatalf("%s expired call outcome = %s, want %s", tc.kind, end.Outcome, proto.OutcomeTimedOut)
		}
	}
}

func TestReadFileLargeChunkOptIn(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	const fileSize = 5 << 20
	data := make([]byte, fileSize)
	rng := rand.NewChaCha8([32]byte{7, 8, 9})
	rng.Read(data)
	if err := os.WriteFile(filepath.Join(root, "big.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	var st hostexec.Info
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "big.bin"}, &st)
	if !strings.HasPrefix(st.Version, "m:") {
		t.Fatalf("stat(5MiB) version = %q, want m:... metadata version", st.Version)
	}
	wantVer := st.Version

	// Old server omits max_chunk: daemon stays capped at 128 KiB in 1 chunk.
	rawOld, err := json.Marshal(map[string]any{
		"world": w, "path": "big.bin", "off": 0, "max": fileSize,
	})
	if err != nil {
		t.Fatal(err)
	}
	oldID := callID()
	h.x.Call(proto.Call{ID: oldID, Kind: hostexec.OpFSRead, Payload: rawOld, Epoch: 1, TimeoutMS: 10000})
	end, rep := h.result(oldID)
	var oldRes hostexec.FSReadRes
	if end.Outcome != proto.OutcomeCompleted || rep.Err != nil || json.Unmarshal(rep.Result, &oldRes) != nil {
		t.Fatalf("old read: end %+v err %v", end, rep.Err)
	}
	if len(oldRes.Data) != hostexec.MaxRead || oldRes.Version != wantVer || len(h.sink.of(oldID)) != 1 {
		t.Fatalf("old read: %d bytes in %d chunks version %q, want %d bytes in 1 chunk version %q",
			len(oldRes.Data), len(h.sink.of(oldID)), oldRes.Version, hostexec.MaxRead, wantVer)
	}

	// Opt-in large chunk spans multiple protocol chunks and reads 5 MiB in
	// 6 RPCs (5 x 1 MiB + 1 empty EOF) instead of 41 at 128 KiB.
	var got []byte
	rpcs := 0
	for off := int64(0); ; {
		id := callID()
		end, rep := h.call(id, hostexec.OpFSRead, hostexec.FSReadReq{
			World: w, Path: "big.bin", Off: off, Max: fileSize, MaxChunk: hostexec.MaxLargeRead,
		}, 20*time.Second)
		var r hostexec.FSReadRes
		if end.Outcome != proto.OutcomeCompleted || rep.Err != nil || json.Unmarshal(rep.Result, &r) != nil {
			t.Fatalf("large read %d: end %+v err %v", rpcs, end, rep.Err)
		}
		rpcs++
		if r.Version != wantVer {
			t.Fatalf("large read %d version = %q, want %q", rpcs, r.Version, wantVer)
		}
		if rpcs == 1 {
			chunks1 := h.sink.of(id)
			if len(r.Data) != hostexec.MaxLargeRead || len(chunks1) < 2 {
				t.Fatalf("large read 1: %d bytes in %d chunks, want %d bytes in >1 chunks",
					len(r.Data), len(chunks1), hostexec.MaxLargeRead)
			}
			for i, ch := range chunks1 {
				if len(ch.Data) > hostexec.ChunkBytes {
					t.Fatalf("chunk %d size %d exceeds ChunkBytes %d", i, len(ch.Data), hostexec.ChunkBytes)
				}
			}
		}
		if len(r.Data) == 0 {
			break
		}
		got = append(got, r.Data...)
		off += int64(len(r.Data))
	}
	if rpcs != 6 {
		t.Fatalf("large read RPCs = %d, want 6", rpcs)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("reassembled %d bytes, differs from original %d bytes", len(got), len(data))
	}

	// A caller asking for more than MaxLargeRead is clamped to MaxLargeRead.
	var clamped hostexec.FSReadRes
	h.ok(hostexec.OpFSRead, hostexec.FSReadReq{
		World: w, Path: "big.bin", Off: 0, Max: fileSize, MaxChunk: 32 << 20,
	}, &clamped)
	if len(clamped.Data) != hostexec.MaxLargeRead {
		t.Fatalf("clamped read = %d bytes, want %d", len(clamped.Data), hostexec.MaxLargeRead)
	}

	// A positive MaxChunk below MaxRead does not shrink below the 128 KiB default.
	var floored hostexec.FSReadRes
	h.ok(hostexec.OpFSRead, hostexec.FSReadReq{
		World: w, Path: "big.bin", Off: 0, Max: 256 << 10, MaxChunk: 1024,
	}, &floored)
	if len(floored.Data) != hostexec.MaxRead {
		t.Fatalf("small MaxChunk read = %d bytes, want %d", len(floored.Data), hostexec.MaxRead)
	}

	// Negative MaxChunk is refused.
	if code := h.refused(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "big.bin", Max: 10, MaxChunk: -1}); code != hostexec.CodeInvalid {
		t.Fatalf("negative MaxChunk code = %q, want %q", code, hostexec.CodeInvalid)
	}
}

func TestCurrentAndFSOpsDoNotBlockOnFIFO(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	if v, exists, err := hostexec.CurrentForTest(t.Context(), filepath.Join(root, "absent"), "absent"); err != nil || exists || v != "" {
		t.Fatalf("missing file: current = (%q, %v, %v), want (\"\", false, nil)", v, exists, err)
	}

	fifoPath := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	var re *hostexec.Error
	if _, _, err := hostexec.CurrentForTest(t.Context(), fifoPath, "pipe"); !errors.As(err, &re) || re.Code != hostexec.CodeInvalid {
		t.Fatalf("current(fifo) err = %v, want %q refusal", err, hostexec.CodeInvalid)
	}

	var st hostexec.Info
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "pipe"}, &st)
	if st.IsDir || st.Version != "" {
		t.Fatalf("stat(fifo) = %+v, want non-dir with empty version", st)
	}

	for _, tc := range []struct {
		name  string
		guard hostexec.Guard
	}{
		{"any", hostexec.Guard{Kind: hostexec.GuardAny}},
		{"absent", hostexec.Guard{Kind: hostexec.GuardAbsent}},
		{"version", hostexec.Guard{Kind: hostexec.GuardVersion, Version: "v1"}},
	} {
		if code := h.refused(hostexec.OpFSWrite, hostexec.FSWriteReq{
			World: w, Path: "pipe", Data: []byte("x"), Guard: tc.guard,
		}); code != hostexec.CodeInvalid {
			t.Fatalf("writeFile(%s) on fifo = %q, want %q", tc.name, code, hostexec.CodeInvalid)
		}
	}

	// Even when a reader holds the FIFO open, GuardAny refuses it without writing.
	reader, err := os.OpenFile(fifoPath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if code := h.refused(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "pipe", Data: []byte("must-not-write"), Guard: hostexec.Guard{Kind: hostexec.GuardAny},
	}); code != hostexec.CodeInvalid {
		t.Fatalf("writeFile(any) on fifo with reader = %q, want %q", code, hostexec.CodeInvalid)
	}
	var peek [16]byte
	if n, err := reader.Read(peek[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("fifo reader saw (%d, %v), want (0, EOF)", n, err)
	}

	for _, nonReg := range []string{".", "/dev/null"} {
		if code := h.refused(hostexec.OpFSWrite, hostexec.FSWriteReq{
			World: w, Path: nonReg, Data: []byte("x"), Guard: hostexec.Guard{Kind: hostexec.GuardAny},
		}); code != hostexec.CodeInvalid {
			t.Fatalf("writeFile(any) on %s = %q, want %q", nonReg, code, hostexec.CodeInvalid)
		}
	}

	if code := h.refused(hostexec.OpFSRemove, hostexec.FSRemoveReq{
		World: w, Path: "pipe", Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: "v1"},
	}); code != hostexec.CodeInvalid {
		t.Fatalf("removeFile(version) on fifo = %q, want %q", code, hostexec.CodeInvalid)
	}

	// Guarded writes on regular files still work immediately (fmu was released).
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "after.txt", Data: []byte("ok"), Guard: hostexec.Guard{Kind: hostexec.GuardAbsent},
	}, nil)
}

func TestWriteFileLargeVersionFromFD(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	large := make([]byte, hostexec.ContentHashMax+4096)
	rand.NewChaCha8([32]byte{21, 22, 23}).Read(large)

	var wr hostexec.FSWriteRes
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "large.bin", Data: large, Guard: hostexec.Guard{Kind: hostexec.GuardAny},
	}, &wr)
	if !strings.HasPrefix(wr.Version, "m:") {
		t.Fatalf("writeFile(>256KiB) version = %q, want m:... metadata version", wr.Version)
	}
	fi, err := os.Stat(filepath.Join(root, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if want := hostexec.MetaVersionForTest(fi); wr.Version != want {
		t.Fatalf("writeFile(>256KiB) version = %q, want %q", wr.Version, want)
	}

	// Prove writeRegular derives metaVersion from the open fd rather than
	// re-statting by path: unlinking or replacing the path while f is open
	// still succeeds and returns the written inode's version.
	t.Run("unlinked_path", func(t *testing.T) {
		p := filepath.Join(root, "unlinked.bin")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|syscall.O_NONBLOCK, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		origFI, err := f.Stat()
		if err != nil {
			f.Close()
			t.Fatal(err)
		}
		origSt := origFI.Sys().(*syscall.Stat_t)
		if err := os.Remove(p); err != nil {
			f.Close()
			t.Fatal(err)
		}
		ver, err := hostexec.WriteRegularForTest(f, large)
		if err != nil {
			t.Fatalf("writeRegular on unlinked fd failed: %v", err)
		}
		wantPrefix := "m:"
		if !strings.HasPrefix(ver, wantPrefix) {
			t.Fatalf("version = %q, want %q prefix", ver, wantPrefix)
		}
		// Format on Unix: m:<dev>:<ino>:<size>:<mtime>:<ctime>
		parts := strings.Split(ver, ":")
		if len(parts) != 6 {
			t.Fatalf("version = %q, want 6 colon-separated fields", ver)
		}
		// Verify the version is bound to the original unlinked inode and written size.
		if parts[2] != strings.Split(hostexec.MetaVersionForTest(origFI), ":")[2] ||
			parts[3] != strings.Split(wr.Version, ":")[3] {
			t.Fatalf("version = %q, want inode %d and size %d", ver, origSt.Ino, len(large))
		}
	})

	t.Run("replaced_path", func(t *testing.T) {
		p := filepath.Join(root, "replaced.bin")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|syscall.O_NONBLOCK, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(p); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("R"), len(large)+1024), 0o644); err != nil {
			f.Close()
			t.Fatal(err)
		}
		repFI, err := os.Stat(p)
		if err != nil {
			f.Close()
			t.Fatal(err)
		}
		repVer := hostexec.MetaVersionForTest(repFI)

		ver, err := hostexec.WriteRegularForTest(f, large)
		if err != nil {
			t.Fatalf("writeRegular on replaced path failed: %v", err)
		}
		if ver == repVer {
			t.Fatalf("version = %q matched replacement file %q (re-statted by path)", ver, repVer)
		}
	})
}

func TestReadBoundedHonorsCancel(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := &triggerReader{maxRead: 1}
		if _, err := hostexec.ReadBoundedForTest(ctx, r, 256<<10); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if r.reads != 0 {
			t.Fatalf("reads = %d, want 0", r.reads)
		}
	})
	t.Run("already timed out", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		r := &triggerReader{maxRead: 1}
		if _, err := hostexec.ReadBoundedForTest(ctx, r, 256<<10); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if r.reads != 0 {
			t.Fatalf("reads = %d, want 0", r.reads)
		}
	})
	t.Run("canceled mid-read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := &triggerReader{
			maxRead: 10,
			onRead: func(n int) {
				if n == 2 {
					cancel()
				}
			},
		}
		if _, err := hostexec.ReadBoundedForTest(ctx, r, 512<<10); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if r.reads != 2 {
			t.Fatalf("reads = %d, want 2 (stopped immediately after cancel)", r.reads)
		}
	})
	t.Run("deadline exceeded mid-read", func(t *testing.T) {
		ctx := &errCtx{Context: t.Context()}
		r := &triggerReader{
			maxRead: 10,
			onRead: func(n int) {
				if n == 2 {
					e := context.DeadlineExceeded
					ctx.err.Store(&e)
				}
			},
		}
		if _, err := hostexec.ReadBoundedForTest(ctx, r, 512<<10); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if r.reads != 2 {
			t.Fatalf("reads = %d, want 2 (stopped immediately after deadline)", r.reads)
		}
	})
}

func TestTieredVersionBoundaryAndGuards(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Exact ceiling (256 KiB): SHA-256 content version, consistent across
	// Write -> Stat -> Read, and detects same-size overwrite with preserved mtime.
	smallA := bytes.Repeat([]byte("A"), hostexec.ContentHashMax)
	smallB := bytes.Repeat([]byte("B"), hostexec.ContentHashMax)
	sumA := sha256.Sum256(smallA)
	wantSmallA := hex.EncodeToString(sumA[:16])
	sumB := sha256.Sum256(smallB)
	wantSmallB := hex.EncodeToString(sumB[:16])

	var wr hostexec.FSWriteRes
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: "edge.bin", Data: smallA}, &wr)
	if wr.Version != wantSmallA {
		t.Fatalf("Write(256KiB) version = %q, want SHA-256 %q", wr.Version, wantSmallA)
	}
	var st hostexec.Info
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "edge.bin"}, &st)
	if st.Version != wantSmallA {
		t.Fatalf("Stat(256KiB) version = %q, want %q", st.Version, wantSmallA)
	}
	var rd hostexec.FSReadRes
	h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "edge.bin", Off: 0, Max: 16}, &rd)
	if rd.Version != wantSmallA || string(rd.Data) != "AAAAAAAAAAAAAAAA" {
		t.Fatalf("Read(256KiB) = (%q, %q), want version %q", rd.Data, rd.Version, wantSmallA)
	}
	edgePath := filepath.Join(root, "edge.bin")
	fi, err := os.Stat(edgePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edgePath, smallB, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(edgePath, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "edge.bin"}, &st)
	if st.Version != wantSmallB || st.Version == wantSmallA {
		t.Fatalf("Stat(256KiB overwritten with preserved mtime) version = %q, want %q", st.Version, wantSmallB)
	}

	// Crossing upward above ceiling (> 256 KiB, 300 KiB): Write -> Stat ->
	// current -> chunked Read all agree on the same "m:..." metadata version.
	large := make([]byte, 300<<10)
	rand.NewChaCha8([32]byte{11, 12, 13}).Read(large)
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "edge.bin", Data: large,
		Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: wantSmallB},
	}, &wr)
	if !strings.HasPrefix(wr.Version, "m:") {
		t.Fatalf("Write(300KiB) version = %q, want m:...", wr.Version)
	}
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "edge.bin"}, &st)
	if st.Version != wr.Version {
		t.Fatalf("Stat(300KiB) version = %q, want Write version %q", st.Version, wr.Version)
	}
	cur, exists, err := hostexec.CurrentForTest(t.Context(), edgePath, "edge.bin")
	if err != nil || !exists || cur != wr.Version {
		t.Fatalf("current(300KiB) = (%q, %v, %v), want (%q, true, nil)", cur, exists, err, wr.Version)
	}
	var got []byte
	for off := int64(0); ; {
		var chunk hostexec.FSReadRes
		h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "edge.bin", Off: off, Max: 64 << 10}, &chunk)
		if chunk.Version != wr.Version {
			t.Fatalf("Read(300KiB, off=%d) version = %q, want %q", off, chunk.Version, wr.Version)
		}
		if len(chunk.Data) == 0 {
			break
		}
		got = append(got, chunk.Data...)
		off += int64(len(chunk.Data))
	}
	if !bytes.Equal(got, large) {
		t.Fatalf("reassembled 300KiB = %d bytes, differs from written data", len(got))
	}

	// Guarded write with stale SHA-256 version is refused; current metadata
	// version succeeds and transitions back to SHA-256 when shrinking.
	if code := h.refused(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "edge.bin", Data: []byte("tiny"),
		Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: wantSmallB},
	}); code != hostexec.CodeConflict {
		t.Fatalf("stale write code = %q, want %q", code, hostexec.CodeConflict)
	}
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{
		World: w, Path: "edge.bin", Data: []byte("tiny"),
		Guard: hostexec.Guard{Kind: hostexec.GuardVersion, Version: wr.Version},
	}, &wr)
	sumTiny := sha256.Sum256([]byte("tiny"))
	if wr.Version != hex.EncodeToString(sumTiny[:16]) {
		t.Fatalf("shrunk file version = %q, want SHA-256", wr.Version)
	}
}

// Large-file stat uses os.Stat metadata without opening the file; large-file
// read seeks directly to the requested slice and returns empty immediately at
// or past EOF.
func TestLargeFileStatNoOpenAndSeekRead(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Create a 100 MiB sparse file with a marker near the end so a full scan
	// would be unnecessary and a seek reads only the marker slice.
	const sparseSize = 100 << 20
	const markerOff = 99 << 20
	const marker = "MARKER-AT-99M"
	sparsePath := filepath.Join(root, "sparse.bin")
	f, err := os.Create(sparsePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(sparseSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(marker), markerOff); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var st hostexec.Info
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "sparse.bin"}, &st)
	if st.Size != sparseSize || !strings.HasPrefix(st.Version, "m:") {
		t.Fatalf("stat(sparse) = %+v, want size %d and m:... version", st, sparseSize)
	}

	var slice hostexec.FSReadRes
	h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "sparse.bin", Off: markerOff, Max: int64(len(marker))}, &slice)
	if string(slice.Data) != marker || slice.Version != st.Version {
		t.Fatalf("seek read = (%q, %q), want (%q, %q)", slice.Data, slice.Version, marker, st.Version)
	}

	for _, off := range []int64{sparseSize, sparseSize + 4096} {
		var eof hostexec.FSReadRes
		h.ok(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "sparse.bin", Off: off, Max: 1024}, &eof)
		if len(eof.Data) != 0 || eof.Version != st.Version {
			t.Fatalf("read at off=%d = (%d bytes, %q), want (0, %q)", off, len(eof.Data), eof.Version, st.Version)
		}
	}

	// Prove stat(large) does not open the file: an unreadable (0000) file over
	// contentHashMax still stats cleanly with its metadata version.
	if os.Geteuid() != 0 {
		noRead := filepath.Join(root, "noread.bin")
		if err := os.WriteFile(noRead, bytes.Repeat([]byte("x"), hostexec.ContentHashMax+1), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noRead, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noRead, 0o644) })

		var nr hostexec.Info
		h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "noread.bin"}, &nr)
		if nr.Size != hostexec.ContentHashMax+1 || !strings.HasPrefix(nr.Version, "m:") {
			t.Fatalf("stat(0000 large) = %+v, want m:... version without opening file", nr)
		}
	}
}

func TestFSGetRejectsFIFOAndUnreadable(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	fifoPath := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}
	end, body := h.getRaw(hostexec.FSGetReq{World: w, Paths: []string{"pipe"}})
	head, _ := decodeFSGet(t, body)
	if end.Outcome != proto.OutcomeCompleted || head.Err == nil || head.Err.Code != hostexec.CodeInvalid {
		t.Fatalf("fifo fs.get: end=%+v head=%+v, want %s", end, head, hostexec.CodeInvalid)
	}

	if os.Geteuid() != 0 {
		noRead := filepath.Join(root, "secret.txt")
		if err := os.WriteFile(noRead, []byte("nope"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(noRead, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noRead, 0o644) })
		end, _ := h.getRaw(hostexec.FSGetReq{World: w, Paths: []string{"secret.txt"}})
		if end.Outcome != proto.OutcomeFailed {
			t.Fatalf("unreadable fs.get: end=%+v, want failed", end)
		}
	}
}
