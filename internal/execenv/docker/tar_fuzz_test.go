package docker

import (
	"archive/tar"
	"bytes"
	"testing"
)

func FuzzUnpackTar(f *testing.F) {
	var seed bytes.Buffer
	tw := tar.NewWriter(&seed)
	if err := tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o600, Size: 2}); err != nil {
		f.Fatal(err)
	}
	if _, err := tw.Write([]byte("ok")); err != nil {
		f.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		f.Fatal(err)
	}
	f.Add(seed.Bytes())
	f.Add([]byte("bad header"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		files, err := unpackTar(bytes.NewReader(b), 1<<20)
		if err != nil {
			return
		}
		total := 0
		for name, data := range files {
			if !isSafePath(name) || name != normalizePath(name) {
				t.Fatalf("unsafe extracted name %q", name)
			}
			total += len(data)
		}
		if total > 1<<20 || len(files) > maxUnpackFiles {
			t.Fatalf("unbounded extraction: %d files, %d bytes", len(files), total)
		}
	})
}
