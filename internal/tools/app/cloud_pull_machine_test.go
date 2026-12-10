//go:build darwin || linux

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	machineenv "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/machine/transport/inproc"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

type machinePlainSealer struct{}

func (machinePlainSealer) Seal(_ machinedomain.CallID, h http.Header) (machinedomain.SealedHeaders, error) {
	return json.Marshal(h)
}

func (machinePlainSealer) Open(_ machinedomain.CallID, s machinedomain.SealedHeaders) (http.Header, error) {
	var h http.Header
	return h, json.Unmarshal(s, &h)
}

func openMachineWorldForTools(t *testing.T, maxMsg int64) (execenv.World, string) {
	t.Helper()
	db, err := sqlite.Open(t.Context(), "sqlite:"+t.TempDir(), []store.Migrations{machinesql.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := machinesql.New(db)
	svc, err := machineapp.New(machineapp.Config{
		Tx:        db,
		Bind:      st.Bind,
		Reader:    st,
		Wakeups:   st,
		Sealer:    machinePlainSealer{},
		Holds:     db.Process(),
		Clock:     wallclock.Clock{},
		Supported: machinedomain.SupportedThrough(machinedomain.ProtocolVersion(proto.Current)),
	})
	if err != nil {
		t.Fatal(err)
	}
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-tools", Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	link, err := inproc.Start(ctx, svc, x, owner, machinedomain.InstallID("inst-tools"), machinedomain.Metadata{Hostname: "desk"})
	if err != nil {
		x.Close()
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := link.Close(context.Background()); err != nil {
			t.Error(err)
		}
		x.Close()
		cancel()
	})
	root := filepath.Join(t.TempDir(), "mount")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	p := machineenv.New(svc, wallclock.Clock{}, 0, maxMsg)
	ref, err := p.Ensure(t.Context(), machineenv.WorldKey(link.Machine(), "ws"), execenv.Spec{Owner: owner, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.Open(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return w, root
}

// Pulling a >18 MiB attachment and cloud files (including Unix '\' names) onto
// a real 1.2 machine world streams through treeFS.Extract -> fs.put, and
// cloud_push falls back cleanly when treeFS.Archive returns ErrUnsupported.
func TestCloudPullLargeAttachmentAndFilesOnMachineWorld(t *testing.T) {
	// 25 MiB exceeds the 18 MiB single-RPC fs.write base64 limit and requires
	// multi-segment fs.put via execenv.Trees.Extract.
	const attSize = 25 << 20
	bigBytes := bytes.Repeat([]byte("0123456789abcdef"), attSize/16)

	for _, tc := range []struct {
		name   string
		maxMsg int64
	}{
		{"32m", 32 << 20},
		{"1m", 1 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, root := openMachineWorldForTools(t, tc.maxMsg)
			if _, ok := w.FS().(execenv.Trees); !ok {
				t.Fatal("1.2 machine world FS does not implement execenv.Trees")
			}

			blobs := &pullAttachmentBlobs{
				fakeImageBlobs: fakeImageBlobs{
					stored: map[string][]byte{}, mimes: map[string]string{}, sizes: map[string]int64{},
					openCount: map[string]int{}, statCount: map[string]int{},
				},
				names:    map[string]string{"k/big": "recording.bin"},
				zeroHash: map[string]bool{},
			}
			blobs.seed("k/big", "application/octet-stream", bigBytes)

			sp := newMemSpace()
			sp.seed(`docs/a\b.txt`, "backslash-on-unix")
			sp.seed("docs/normal.txt", "hello-machine")

			conv := &pullAttachmentConv{entries: map[string]convapp.StoredAttachment{
				string(owner) + "|b1|n1|0": {Key: "k/big", Name: "recording.bin", Mime: "application/octet-stream"},
			}}
			cat, err := app.RegisterTools(t.Context(), app.Deps{}, app.CloudTools(app.CloudDeps{
				Space: sp, Images: blobs, Conversation: conv, Clock: fixedClock{}, MaxFileSize: 100 << 20,
			}))
			if err != nil {
				t.Fatal(err)
			}

			// 1. Pull 25 MiB attachment into relative dest on machine world.
			inv := cloudCall(domain.ToolCloudPull, `{"path":"attachment:/n1/0","dest":"att"}`, w, nil, nil)
			inv.Scope.Branch = "b1"
			res, err := cat.Execute(t.Context(), inv)
			if err != nil {
				t.Fatalf("pull attachment execute: %v", err)
			}
			out := decodeOut[app.PullOutput](t, res)
			if out.New != 1 || out.Errors != 0 {
				t.Fatalf("pull attachment = %+v, want New=1 Errors=0", out)
			}
			written, err := os.ReadFile(filepath.Join(root, "att", "n1", "0-recording.bin"))
			if err != nil {
				t.Fatalf("read pulled attachment: %v", err)
			}
			if !bytes.Equal(written, bigBytes) {
				t.Fatalf("pulled attachment mismatch: got %d bytes, want %d", len(written), len(bigBytes))
			}

			// Re-pull deduplicates without reopening the blob.
			opensBefore := blobs.openCount["k/big"]
			res2, err := cat.Execute(t.Context(), inv)
			if err != nil {
				t.Fatalf("re-pull attachment execute: %v", err)
			}
			out2 := decodeOut[app.PullOutput](t, res2)
			if out2.Unchanged != 1 || out2.New != 0 || blobs.openCount["k/big"] != opensBefore {
				t.Fatalf("re-pull = %+v opens=%d want=%d", out2, blobs.openCount["k/big"], opensBefore)
			}

			// 2. Pull cloud directory containing Unix '\' filename via streamPull + Extract.
			pullOut := decodeOut[app.PullOutput](t, runCloud(t, cat, domain.ToolCloudPull, `{"path":"docs","dest":"pulled"}`, w, nil))
			if pullOut.New != 2 || pullOut.Errors != 0 {
				t.Fatalf("pull docs = %+v, want New=2 Errors=0", pullOut)
			}
			for rel, want := range map[string]string{
				`a\b.txt`:    "backslash-on-unix",
				"normal.txt": "hello-machine",
			} {
				got, err := os.ReadFile(filepath.Join(root, "pulled", rel))
				if err != nil || string(got) != want {
					t.Fatalf("pulled/%s = %q (%v), want %q", rel, got, err, want)
				}
			}

			// 3. Push from 1.2 machine world falls back cleanly when Archive returns ErrUnsupported.
			pushOut := decodeOut[app.PushOutput](t, runCloud(t, cat, domain.ToolCloudPush, `{"path":"pulled","dest":"roundtrip"}`, w, nil))
			if pushOut.New != 2 || string(sp.data["roundtrip/normal.txt"]) != "hello-machine" {
				t.Fatalf("push roundtrip = %+v", pushOut)
			}
		})
	}
}

var _ kernel.OwnerID = owner
