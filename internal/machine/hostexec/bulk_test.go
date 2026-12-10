//go:build darwin || linux || windows

package hostexec_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

func encodePut(t *testing.T, head hostexec.FSPutHead, raw []byte) []byte {
	t.Helper()
	b, err := json.Marshal(head)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, len(b)+1+len(raw))
	copy(out, b)
	out[len(b)] = '\n'
	copy(out[len(b)+1:], raw)
	return out
}

func (h *host) putRaw(id string, payload []byte, timeout time.Duration) (proto.End, hostexec.Reply) {
	h.t.Helper()
	h.x.Call(proto.Call{ID: id, Kind: hostexec.OpFSPut, Payload: payload, Epoch: 1, TimeoutMS: timeout.Milliseconds()})
	return h.result(id)
}

func (h *host) putOK(head hostexec.FSPutHead, raw []byte) {
	h.t.Helper()
	end, r := h.putRaw(callID(), encodePut(h.t, head, raw), 20*time.Second)
	if end.Outcome != proto.OutcomeCompleted || r.Err != nil {
		h.t.Fatalf("fs.put: end %+v err %v", end, r.Err)
	}
}

func (h *host) putRefused(head hostexec.FSPutHead, raw []byte) string {
	h.t.Helper()
	end, r := h.putRaw(callID(), encodePut(h.t, head, raw), 20*time.Second)
	if end.Outcome != proto.OutcomeCompleted || r.Err == nil {
		h.t.Fatalf("fs.put: end %+v reply %+v, want refusal", end, r)
	}
	return r.Err.Code
}

func TestFSPutMultiSegAndOffsets(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Multiple small files, nested directories, and a 0-byte file in one RPC.
	raw := append([]byte("hello"), []byte("nested-world")...)
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  "sub",
		Segs: []hostexec.FSPutSeg{
			{Path: "sub/a.txt", Off: 0, Len: 5},
			{Path: "sub/d1/d2/b.txt", Off: 0, Len: 12},
			{Path: "sub/empty.txt", Off: 0, Len: 0},
		},
	}, raw)

	for rel, want := range map[string]string{
		"sub/a.txt":       "hello",
		"sub/d1/d2/b.txt": "nested-world",
		"sub/empty.txt":   "",
	} {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q (%v), want %q", rel, got, err, want)
		}
	}

	// Off == 0 truncates an existing longer file; Off > 0 writes at offset.
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  "sub",
		Segs: []hostexec.FSPutSeg{
			{Path: "sub/a.txt", Off: 0, Len: 2},
			{Path: "sub/a.txt", Off: 2, Len: 4},
		},
	}, []byte("ABcdef"))
	if got, err := os.ReadFile(filepath.Join(root, "sub", "a.txt")); err != nil || string(got) != "ABcdef" {
		t.Fatalf("multi-seg same file = %q (%v), want ABcdef", got, err)
	}

	// A subsequent Off == 0 with shorter content truncates cleanly.
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  "sub",
		Segs:  []hostexec.FSPutSeg{{Path: "sub/a.txt", Off: 0, Len: 1}},
	}, []byte("Z"))
	if got, err := os.ReadFile(filepath.Join(root, "sub", "a.txt")); err != nil || string(got) != "Z" {
		t.Fatalf("truncate = %q (%v), want Z", got, err)
	}

	// Empty Segs still creates head.Root.
	h.putOK(hostexec.FSPutHead{World: w, Root: "empty/dir/tree"}, nil)
	fi, err := os.Stat(filepath.Join(root, "empty", "dir", "tree"))
	if err != nil || !fi.IsDir() {
		t.Fatalf("empty segs dir: stat=%v err=%v", fi, err)
	}
}

func TestFSPutValidationAndErrors(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Refused cases: invalid segment metadata or raw length mismatch.
	for _, tc := range []struct {
		name string
		head hostexec.FSPutHead
		raw  []byte
		code string
	}{
		{
			name: "missing world",
			head: hostexec.FSPutHead{World: hostexec.World{Key: "gone", Inc: "0"}, Root: "."},
			code: hostexec.CodeWorldGone,
		},
		{
			name: "empty path",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "", Len: 1}}},
			raw:  []byte("x"),
			code: hostexec.CodeInvalid,
		},
		{
			name: "negative off",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "a", Off: -1, Len: 1}}},
			raw:  []byte("x"),
			code: hostexec.CodeInvalid,
		},
		{
			name: "negative len",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "a", Len: -1}}},
			code: hostexec.CodeInvalid,
		},
		{
			name: "off plus len overflow",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "a", Off: math.MaxInt64 - 1, Len: 2}}},
			raw:  []byte("ab"),
			code: hostexec.CodeInvalid,
		},
		{
			name: "sum less than raw",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "a", Len: 1}}},
			raw:  []byte("ab"),
			code: hostexec.CodeInvalid,
		},
		{
			name: "sum exceeds raw",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "a", Len: 3}}},
			raw:  []byte("ab"),
			code: hostexec.CodeInvalid,
		},
		{
			name: "sum overflow across segs",
			head: hostexec.FSPutHead{World: w, Root: ".", Segs: []hostexec.FSPutSeg{
				{Path: "a", Len: math.MaxInt64},
				{Path: "b", Len: 1},
			}},
			raw:  []byte("a"),
			code: hostexec.CodeInvalid,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := h.putRefused(tc.head, tc.raw); got != tc.code {
				t.Fatalf("refusal code = %q, want %q", got, tc.code)
			}
		})
	}

	// Refusal happens before any write touches disk.
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatalf("rejected put created file a: %v", err)
	}

	// Writing over an existing directory is refused with CodeInvalid.
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := h.putRefused(hostexec.FSPutHead{
		World: w, Root: ".", Segs: []hostexec.FSPutSeg{{Path: "adir", Len: 1}},
	}, []byte("x")); got != hostexec.CodeInvalid {
		t.Fatalf("dir target code = %q, want %q", got, hostexec.CodeInvalid)
	}

	// Malformed framing (missing newline or bad JSON) fails the call.
	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{"no newline", []byte(`{"world":{"key":"k","inc":"i"},"root":"."}`)},
		{"bad json", []byte("{not-json\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end, _ := h.putRaw(callID(), tc.payload, 20*time.Second)
			if end.Outcome != proto.OutcomeFailed {
				t.Fatalf("outcome = %v, want failed", end.Outcome)
			}
		})
	}
}

func TestFSPutAbsolutePathAndInPlaceSemantics(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Absolute path outside world root is resolved like fs.write.
	outside := filepath.Join(t.TempDir(), "ext", "out.txt")
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  filepath.ToSlash(filepath.Dir(outside)),
		Segs:  []hostexec.FSPutSeg{{Path: filepath.ToSlash(outside), Len: 7}},
	}, []byte("outside"))
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
		t.Fatalf("outside = %q (%v), want outside", got, err)
	}

	if runtime.GOOS == "windows" {
		// Explicit Windows drive-letter paths (forward-slash and backslash) and
		// root-relative without drive letter (resolved on the world root's drive).
		vol := filepath.VolumeName(outside)
		if vol == "" {
			t.Fatalf("expected drive letter on Windows temp dir %q", outside)
		}
		bsPath := filepath.Join(t.TempDir(), "winbs", "drive.txt")
		h.putOK(hostexec.FSPutHead{
			World: w,
			Root:  filepath.Dir(bsPath),
			Segs:  []hostexec.FSPutSeg{{Path: bsPath, Len: 5}},
		}, []byte("drive"))
		if got, err := os.ReadFile(bsPath); err != nil || string(got) != "drive" {
			t.Fatalf("backslash drive path %q = %q (%v), want drive", bsPath, got, err)
		}
		noDrive := filepath.ToSlash(strings.TrimPrefix(outside, vol))
		h.putOK(hostexec.FSPutHead{
			World: w,
			Root:  filepath.ToSlash(strings.TrimPrefix(filepath.Dir(outside), vol)),
			Segs:  []hostexec.FSPutSeg{{Path: noDrive, Len: 7}},
		}, []byte("nodrive"))
		if got, err := os.ReadFile(outside); err != nil || string(got) != "nodrive" {
			t.Fatalf("drive-less rooted path %q = %q (%v), want nodrive", noDrive, got, err)
		}
		return
	}

	// On Unix a Windows-style drive prefix is not a volume and stays relative
	// inside the world root (matching resolveIn / fs.write).
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "C:/drive-like/file.txt", Len: 3}},
	}, []byte("rel"))
	if got, err := os.ReadFile(filepath.Join(root, "C:", "drive-like", "file.txt")); err != nil || string(got) != "rel" {
		t.Fatalf("unix drive-like path = %q (%v), want rel", got, err)
	}

	// Symlink following, hard-link inode preservation, mode preservation, and
	// overwrite inside a read-only directory (matching writeFile semantics).
	target := filepath.Join(root, "target.sh")
	if err := os.WriteFile(target, []byte("old-longer-content"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.sh", filepath.Join(root, "sym")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(root, "hard")); err != nil {
		t.Fatal(err)
	}
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "sym", Off: 0, Len: 3}},
	}, []byte("new"))
	if li, err := os.Lstat(filepath.Join(root, "sym")); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced: %v %v", li, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("target mode = %o (%v), want 755", fi.Mode().Perm(), err)
	}
	for _, name := range []string{"target.sh", "hard"} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != "new" {
			t.Fatalf("%s = %q (%v), want new", name, got, err)
		}
	}

	// Read-only directory containing an already writable file.
	roDir := filepath.Join(root, "ro")
	if err := os.Mkdir(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roDir, "f"), []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  "ro",
		Segs:  []hostexec.FSPutSeg{{Path: "ro/f", Off: 0, Len: 5}},
	}, []byte("after"))
	if got, err := os.ReadFile(filepath.Join(roDir, "f")); err != nil || string(got) != "after" {
		t.Fatalf("ro/f = %q (%v), want after", got, err)
	}

	// Unix filename containing backslash and colon is written verbatim.
	weird := `a\b:c.txt`
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "./" + weird, Off: 0, Len: 4}},
	}, []byte("unix"))
	if got, err := os.ReadFile(filepath.Join(root, weird)); err != nil || !bytes.Equal(got, []byte("unix")) {
		t.Fatalf("%q = %q (%v), want unix", weird, got, err)
	}
}

func TestFSPutHonorsContextCancel(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	payload := encodePut(t, hostexec.FSPutHead{
		World: w, Root: "cancel-dir",
		Segs: []hostexec.FSPutSeg{{Path: "cancel-dir/a.txt", Len: 3}},
	}, []byte("abc"))

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.x.DispatchForTest(canceled, hostexec.OpFSPut, payload); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	if _, err := h.x.DispatchForTest(expired, hostexec.OpFSPut, payload); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired err = %v, want context.DeadlineExceeded", err)
	}
	if _, err := os.Stat(filepath.Join(root, "cancel-dir")); !os.IsNotExist(err) {
		t.Fatalf("canceled put created directory: %v", err)
	}
}

func TestFSPutMidBatchPartialWriteAndOffsets(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	// Seed an existing longer file and a blocking directory for the second seg.
	partial := filepath.Join(root, "partial.txt")
	if err := os.WriteFile(partial, []byte("original-longer-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "blocker"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Segment 1 (Off==0) truncates and writes in place; segment 2 fails on a
	// directory. fs.put is intentionally non-transactional: segment 1 remains
	// on disk while the call returns CodeInvalid.
	if code := h.putRefused(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs: []hostexec.FSPutSeg{
			{Path: "partial.txt", Off: 0, Len: 5},
			{Path: "blocker", Off: 0, Len: 1},
		},
	}, []byte("part1X")); code != hostexec.CodeInvalid {
		t.Fatalf("mid-batch dir refusal = %q, want %q", code, hostexec.CodeInvalid)
	}
	if got, err := os.ReadFile(partial); err != nil || string(got) != "part1" {
		t.Fatalf("partial.txt after mid-batch failure = %q (%v), want part1", got, err)
	}

	// Follow-up Off > 0 writes at offset without truncating earlier bytes.
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "partial.txt", Off: 5, Len: 5}},
	}, []byte("-rest"))
	if got, err := os.ReadFile(partial); err != nil || string(got) != "part1-rest" {
		t.Fatalf("partial.txt after offset resume = %q (%v), want part1-rest", got, err)
	}

	// Off > 0 on an absent file creates a zero-prefixed file at the offset.
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "sparse.bin", Off: 4, Len: 3}},
	}, []byte("xyz"))
	wantSparse := []byte{0, 0, 0, 0, 'x', 'y', 'z'}
	if got, err := os.ReadFile(filepath.Join(root, "sparse.bin")); err != nil || !bytes.Equal(got, wantSparse) {
		t.Fatalf("sparse.bin = %x (%v), want %x", got, err, wantSparse)
	}
}
