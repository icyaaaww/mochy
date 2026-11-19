//go:build darwin || linux

package hostexec

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
)

func TestBackToBackBackgroundCommands(t *testing.T) {
	x, err := New(Config{Dir: t.TempDir(), BootID: "boot", Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	ensured, err := x.ensure(EnsureReq{Key: "cycles", Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	world := World{Key: "cycles", Inc: ensured.Inc}
	w, err := x.lookup(world)
	if err != nil {
		t.Fatal(err)
	}
	fdDir := "/proc/self/fd"
	if runtime.GOOS == "darwin" {
		fdDir = "/dev/fd"
	}
	// Names only: ReadDir would stat each entry, and a descriptor closed in
	// between fails the stat on /dev/fd.
	countFD := func() int {
		t.Helper()
		dir, err := os.Open(fdDir)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		names, err := dir.Readdirnames(-1)
		if err != nil {
			t.Fatal(err)
		}
		return len(names)
	}
	var baseline int
	for i := range 200 {
		key := fmt.Sprintf("cycle-%03d", i)
		if err := x.start(StartReq{World: world, Key: key, Script: "echo " + key + "; exec sleep 60"}); err != nil {
			t.Fatal(err)
		}
		result, err := x.read(t.Context(), ProcReadReq{World: world, Key: key, Max: 4096, WaitMS: 10000})
		if err != nil || strings.TrimSpace(string(result.Data)) != key {
			t.Fatalf("cycle %d read: %+v %v", i, result, err)
		}
		meta, ok := readMeta(x.recDir(w, key))
		if !ok {
			t.Fatal("started process has no record")
		}
		if err := x.kill(t.Context(), KillReq{World: world, Key: key, GraceMS: 1}); err != nil {
			t.Fatal(err)
		}
		if err := x.release(KeyReq{World: world, Key: key}); err != nil {
			t.Fatal(err)
		}
		testkit.Eventually(t, "shim and process group released", testkit.Patience, func() bool { return !meta.shimAlive() && !groupAlive(meta.PGID) })
		records, err := os.ReadDir(filepath.Join(x.worldDir(w.Key), "procs"))
		if err != nil || len(records) != 0 {
			t.Fatalf("cycle %d left records: %v %v", i, records, err)
		}
		if i == 4 {
			baseline = countFD()
		}
	}
	testkit.Eventually(t, "file descriptors returned", testkit.Patience, func() bool { return countFD() <= baseline })
}
