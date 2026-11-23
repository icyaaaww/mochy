package tool_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"strings"
	"sync"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	memorytool "github.com/mochyai/mochy/internal/memory/tool"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

type memCloud struct {
	mu    sync.Mutex
	files map[kernel.OwnerID]map[string][]byte
}

func newMemCloud() *memCloud { return &memCloud{files: map[kernel.OwnerID]map[string][]byte{}} }

func (c *memCloud) space(o kernel.OwnerID) map[string][]byte {
	if c.files[o] == nil {
		c.files[o] = map[string][]byte{}
	}
	return c.files[o]
}

func (c *memCloud) put(o kernel.OwnerID, p string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.space(o)[p] = append([]byte(nil), data...)
}

func (c *memCloud) LocalRoot() string { return "" }

func (c *memCloud) List(_ context.Context, o kernel.OwnerID) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]string, len(c.files[o]))
	for p := range c.files[o] {
		out[p] = "tok"
	}
	return maps.Clone(out), nil
}

func (c *memCloud) Read(_ context.Context, o kernel.OwnerID, p string) ([]byte, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.files[o][p]
	if !ok {
		return nil, "", fs.ErrNotExist
	}
	return append([]byte(nil), b...), "tok", nil
}

func (c *memCloud) Write(_ context.Context, o kernel.OwnerID, p string, data []byte, expected string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	sp := c.space(o)
	_, exists := sp[p]
	if expected == "" && exists {
		return app.ErrConflict
	}
	sp[p] = append([]byte(nil), data...)
	return nil
}

func (c *memCloud) PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, error) {
	return func(ctx context.Context, _ store.Tx) error { return c.Write(ctx, o, p, data, expected) }, nil
}

func (c *memCloud) Delete(_ context.Context, o kernel.OwnerID, p string, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.files[o][p]; !ok {
		return fs.ErrNotExist
	}
	delete(c.files[o], p)
	return nil
}

func uniqOwner() kernel.OwnerID {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return kernel.OwnerID("o-" + hex.EncodeToString(b[:]))
}

func findRunTool(t *testing.T, tools []toolrt.Tool, name string) (toolrt.Tool, einotool.InvokableTool) {
	t.Helper()
	for _, rt := range tools {
		info, err := rt.Info(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if info.Name == name {
			return rt, rt.(einotool.InvokableTool)
		}
	}
	t.Fatalf("missing run tool %s", name)
	return nil, nil
}

// RunTools gate execution live via Service.ToolsAllowed(ctx, sc.Owner) without
// requiring any memory_runs record: missing scope fails, disabled config or
// owner switch returns app.ErrOff, toggling memory_settings mid-run takes
// effect immediately, and each owner is gated independently.
func TestRunToolsGateLiveByToolsAllowed(t *testing.T) {
	matrix.Run(t, []store.Migrations{memorydata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		ownerA, ownerB := uniqOwner(), uniqOwner()
		mc := newMemCloud()
		mc.put(ownerA, domain.SummaryFile, []byte("v1\n\n## User Profile\nAlice.\n"))
		mc.put(ownerB, domain.SummaryFile, []byte("v1\n\n## User Profile\nBob.\n"))

		cfg := domain.DefaultConfig()
		cfg.Enabled = true
		cfg.UseMemories = true
		cfg.DedicatedTools = true
		svc := app.New(cfg, app.Deps{DB: db, Bind: memorydata.Binder(db), Cloud: mc})
		settings := app.NewSettingsService(db, memorydata.Binder(db))

		tools := memorytool.RunTools(svc)
		if len(tools) != 4 {
			t.Fatalf("got %d run tools, want 4", len(tools))
		}
		rtRead, readTool := findRunTool(t, tools, memorytool.Read)
		rtNote, noteTool := findRunTool(t, tools, memorytool.AddNote)
		if rtRead.Traits().Group != memorytool.Group || rtRead.Traits().Idempotent != tool.Yes {
			t.Fatalf("read traits = %+v", rtRead.Traits())
		}
		if rtNote.Traits().Group != memorytool.Group || rtNote.Traits().Idempotent != tool.No {
			t.Fatalf("note traits = %+v", rtNote.Traits())
		}

		// Missing scope is refused.
		if _, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`); err == nil {
			t.Fatal("expected error without scope")
		}

		optA := toolrt.WithScope(toolrt.Scope{Owner: ownerA})
		optB := toolrt.WithScope(toolrt.Scope{Owner: ownerB})

		// Switch off -> app.ErrOff.
		if _, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optA); !errors.Is(err, app.ErrOff) {
			t.Fatalf("switch off: err = %v, want app.ErrOff", err)
		}

		// Enable ownerA only: ownerA succeeds (with zero memory_runs rows!), ownerB stays off.
		if _, err := settings.SetEnabled(ctx, kernel.Principal{Owner: ownerA}, true); err != nil {
			t.Fatal(err)
		}
		got, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optA)
		if err != nil || !strings.Contains(got, "Alice.") {
			t.Fatalf("enabled read = (%q, %v)", got, err)
		}
		if _, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optB); !errors.Is(err, app.ErrOff) {
			t.Fatalf("ownerB while only ownerA enabled: err = %v, want app.ErrOff", err)
		}
		if out, err := noteTool.InvokableRun(ctx, `{"filename":"2026-11-01T12-00-00-pref.md","note":"prefers tabs"}`, optA); err != nil || out != "{}" {
			t.Fatalf("add note = (%q, %v)", out, err)
		}

		// Turning the switch off mid-run immediately blocks subsequent tool calls.
		if _, err := settings.SetEnabled(ctx, kernel.Principal{Owner: ownerA}, false); err != nil {
			t.Fatal(err)
		}
		if _, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optA); !errors.Is(err, app.ErrOff) {
			t.Fatalf("after live disable: err = %v, want app.ErrOff", err)
		}

		// Re-enabling immediately restores access.
		if _, err := settings.SetEnabled(ctx, kernel.Principal{Owner: ownerA}, true); err != nil {
			t.Fatal(err)
		}
		if got, err := readTool.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optA); err != nil || !strings.Contains(got, "Alice.") {
			t.Fatalf("after live re-enable = (%q, %v)", got, err)
		}

		// Deployment disabling DedicatedTools or UseMemories blocks even when owner switch is on.
		for _, tc := range []struct {
			name           string
			use, dedicated bool
		}{
			{"dedicated off", true, false},
			{"use off", false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := cfg
				c.UseMemories, c.DedicatedTools = tc.use, tc.dedicated
				offSvc := app.New(c, app.Deps{DB: db, Bind: memorydata.Binder(db), Cloud: mc})
				_, rt := findRunTool(t, memorytool.RunTools(offSvc), memorytool.Read)
				if _, err := rt.InvokableRun(ctx, `{"path":"memory_summary.md"}`, optA); !errors.Is(err, app.ErrOff) {
					t.Fatalf("err = %v, want app.ErrOff", err)
				}
			})
		}
	})
}
