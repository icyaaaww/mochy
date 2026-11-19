package docker

// Ported from the old runner's internal/infra/sandbox/docker/tar_test.go
// (TestUnpackTar_*): an archive out of a container yields regular files
// only, inside the root, within the file and byte limits.

import (
	"archive/tar"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

type tarItem struct {
	hdr  tar.Header
	data string
}

func buildTar(t *testing.T, entries ...tarItem) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := e.hdr
		if h.Typeflag == tar.TypeReg {
			h.Size, h.Mode = int64(len(e.data)), 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func reg(name, data string) tarItem {
	return tarItem{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg}, data: data}
}

func TestUnpackTar_PathTraversal(t *testing.T) {
	buf := buildTar(t, reg("../etc/passwd", "evil"), reg("a/../../x", "evil"), reg("safe.txt", "good"), reg("/abs.txt", "abs"))
	files, err := unpackTar(buf, 1<<20)
	if err != nil {
		t.Fatalf("unpackTar: %v", err)
	}
	if len(files) != 2 || string(files["safe.txt"]) != "good" || string(files["abs.txt"]) != "abs" {
		t.Fatalf("files = %v, want safe.txt and abs.txt only", files)
	}
}

func TestUnpackTar_ExceedsMaxBytes(t *testing.T) {
	buf := buildTar(t, reg("a.txt", strings.Repeat("x", 300)), reg("b.txt", strings.Repeat("y", 300)))
	_, err := unpackTar(buf, 512)
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("err = %v, want the byte limit", err)
	}
	// Exactly at the limit is allowed.
	buf = buildTar(t, reg("a.txt", strings.Repeat("x", 512)))
	if files, err := unpackTar(buf, 512); err != nil || len(files["a.txt"]) != 512 {
		t.Fatalf("at the limit: %d bytes, %v", len(files["a.txt"]), err)
	}
}

func TestUnpackTar_SkipsSymlinks(t *testing.T) {
	buf := buildTar(t,
		tarItem{hdr: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
		tarItem{hdr: tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "real.txt"}},
		tarItem{hdr: tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755}},
		reg("real.txt", "ok"))
	files, err := unpackTar(buf, 1<<20)
	if err != nil {
		t.Fatalf("unpackTar: %v", err)
	}
	if len(files) != 1 || string(files["real.txt"]) != "ok" {
		t.Fatalf("files = %v, want real.txt only", files)
	}
}

func TestUnpackTar_TooManyFiles(t *testing.T) {
	entries := make([]tarItem, 0, maxUnpackFiles+1)
	for i := range maxUnpackFiles {
		entries = append(entries, reg(fmt.Sprintf("f%d", i), ""))
	}
	if files, err := unpackTar(buildTar(t, entries...), 1<<20); err != nil || len(files) != maxUnpackFiles {
		t.Fatalf("at the limit: %d files, %v", len(files), err)
	}
	entries = append(entries, reg("one-more", ""))
	if _, err := unpackTar(buildTar(t, entries...), 1<<20); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err = %v, want the file limit", err)
	}
}

func TestUnpackTar_Empty(t *testing.T) {
	files, err := unpackTar(buildTar(t), 1<<20)
	if err != nil || len(files) != 0 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	if _, err := unpackTar(strings.NewReader("not a tar"), 1<<20); err == nil {
		t.Fatal("a broken archive unpacked")
	}
}

func TestIsSafePath(t *testing.T) {
	for p, safe := range map[string]bool{"a.txt": true, "a/b": true, "..": false, "../a": false, "..a": true} {
		if got := isSafePath(normalizePath(p)); got != safe {
			t.Errorf("isSafePath(%q) = %v, want %v", p, got, safe)
		}
	}
}

// The walk listing: sizes and sums matched by path, a name with spaces
// kept, a line that does not parse skipped, and a file the image could not
// hash left without a sum.
func TestParseWalk(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	out := "3 ./a.txt\n5 ./d/b c.md\nnope\n7 ./unhashed\n" + walkSep + "\n" + sum + "  ./a.txt\n" + sum + "  ./d/b c.md\nshort\n"
	got := parseWalk(out)
	if len(got) != 3 || got[0].Rel != "a.txt" || got[0].Size != 3 || len(got[0].SHA256) != 32 ||
		got[1].Rel != "d/b c.md" || got[1].Size != 5 || len(got[1].SHA256) != 32 ||
		got[2].Rel != "unhashed" || got[2].SHA256 != nil {
		t.Fatalf("parseWalk = %+v", got)
	}
}
