//go:build darwin || linux

package hostexec_test

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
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
