//go:build darwin || linux

package hostexec_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

func TestWorldIncarnations(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, root := h.world()
	var again hostexec.EnsureRes
	h.ok(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: w.Key, Root: root}, &again)
	if again.Inc != w.Inc {
		t.Fatalf("Ensure again = %q, want %q", again.Inc, w.Inc)
	}
	h.ok(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: w.Key, Check: w.Inc}, nil)
	if err := os.WriteFile(filepath.Join(root, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "k", Argv: []string{"echo", "x"}}, nil)
	h.ok(hostexec.OpWorldDestroy, hostexec.DestroyReq{World: w}, nil)
	h.ok(hostexec.OpWorldDestroy, hostexec.DestroyReq{World: w}, nil) // idempotent
	if _, err := os.Stat(filepath.Join(root, "keep")); err != nil {
		t.Fatalf("Destroy touched the root: %v", err)
	}
	var fresh hostexec.EnsureRes
	h.ok(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: w.Key, Root: root}, &fresh)
	for _, tc := range []struct {
		name string
		kind string
		req  any
		want string
	}{
		{"old incarnation is gone", hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "keep"}, hostexec.CodeWorldGone},
		{"check of old incarnation", hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: w.Key, Check: w.Inc}, hostexec.CodeWorldGone},
		{"old key on new incarnation", hostexec.OpProcessRead,
			hostexec.ProcReadReq{World: hostexec.World{Key: w.Key, Inc: fresh.Inc}, Key: "k", Max: 1}, hostexec.CodeNoKey},
		{"key bound to another root", hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: w.Key, Root: t.TempDir()}, hostexec.CodeInvalid},
		{"relative root", hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: "w-rel", Root: "rel"}, hostexec.CodeInvalid},
		{"missing root", hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: "w-missing", Root: filepath.Join(root, "nope")}, hostexec.CodeInvalid},
		{"missing file", hostexec.OpFSStat,
			hostexec.PathReq{World: hostexec.World{Key: w.Key, Inc: fresh.Inc}, Path: "absent"}, hostexec.CodeNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if fresh.Inc == w.Inc {
				t.Fatal("Ensure after Destroy reused the incarnation")
			}
			if got := h.refused(tc.kind, tc.req); got != tc.want {
				t.Fatalf("code %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRestartJudgesUnsupervisedProcesses(t *testing.T) {
	dir := t.TempDir()
	first := newHost(t, dir, "boot-1")
	w, _ := first.world()
	for _, k := range []string{"short", "long"} {
		first.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: k, Argv: []string{"sh", "-c", "echo " + k + "; exec sleep 30"}}, nil)
	}
	first.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "done", Argv: []string{"echo", "done"}}, nil)
	if out, e := first.readOut(w, "done"); out != "done\n" || e.Code != 0 {
		t.Fatalf("done = %q %+v", out, e)
	}
	first.x.Close()

	// Same boot: a still running group is adopted, and Kill ends it with
	// the status its shim sealed.
	same := newHost(t, dir, "boot-1")
	var wr hostexec.ProcWaitRes
	same.ok(hostexec.OpProcessWait, hostexec.ProcWaitReq{World: w, Key: "short", WaitMS: 300}, &wr)
	if wr.Exit != nil {
		t.Fatalf("adopted process sealed early: %+v", wr.Exit)
	}
	same.ok(hostexec.OpProcessKill, hostexec.KillReq{World: w, Key: "short", GraceMS: 200}, nil)
	if out, e := same.readOut(w, "short"); out != "short\n" || e.Signal != "TERM" || e.Lost {
		t.Fatalf("killed adopted = %q %+v, want TERM with its output", out, e)
	}
	same.x.Close()

	// Another boot: nothing of the old boot can run; sealed exits stay.
	next := newHost(t, dir, "boot-2")
	if out, e := next.readOut(w, "long"); out != "long\n" || !e.Lost {
		t.Fatalf("after reboot = %q %+v, want Lost", out, e)
	}
	if _, e := next.readOut(w, "done"); e.Code != 0 || e.Lost {
		t.Fatalf("sealed exit changed after reboot: %+v", e)
	}
	next.ok(hostexec.OpWorldDestroy, hostexec.DestroyReq{World: w}, nil)
}

func TestWorldDefaultRoot(t *testing.T) {
	root := t.TempDir()
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-1", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink()}
	x.Attach(1, proto.Current, h.sink.send)
	var res hostexec.EnsureRes
	h.ok(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: "w-default"}, &res)
	if err := os.WriteFile(filepath.Join(root, "here"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: hostexec.World{Key: "w-default", Inc: res.Inc}, Path: "here"}, nil)

	bare := newHost(t, t.TempDir(), "boot-1")
	if got := bare.refused(hostexec.OpWorldEnsure, hostexec.EnsureReq{Key: "w-none"}); got != hostexec.CodeInvalid {
		t.Fatalf("Ensure without any root: code %q, want %q", got, hostexec.CodeInvalid)
	}
}
