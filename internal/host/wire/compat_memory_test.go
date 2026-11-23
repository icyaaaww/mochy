package wire

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func memoryOn() Options {
	cfg := memorydomain.DefaultConfig()
	cfg.Enabled = true
	return Options{Memory: cfg}
}

// The memory routes exist only where memory is on, as the old router
// mounted them.
func TestCompatMemoryRoutesOnlyWhenOn(t *testing.T) {
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		for _, rt := range []struct{ method, path string }{{http.MethodGet, "/api/v1/memories/readiness"}, {http.MethodDelete, "/api/v1/memories"}} {
			if code, isFallback := fallback(t, p, rt.method, rt.path, ""); !isFallback {
				t.Fatalf("%s %s = %d with memory off, want the fallback 404", rt.method, rt.path, code)
			}
		}
	})
}

// Readiness is the caller's: not ready before any consolidation, the
// threshold defaults to 20 and is bounded to 1-4096; a reset of nothing
// succeeds.
func TestCompatMemoryReadinessAndReset(t *testing.T) {
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProcWith(t, db, memoryOn())
		var got struct {
			Ready          bool `json:"ready"`
			MaxThreadCount int  `json:"max_thread_count"`
			ValidSummary   bool `json:"valid_summary"`
		}
		p.call(http.MethodGet, "/api/v1/memories/readiness", nil, http.StatusOK, &got)
		if got.Ready || got.MaxThreadCount != 0 || got.ValidSummary {
			t.Fatalf("readiness %+v", got)
		}
		for _, q := range []string{"0", "4097", "x"} {
			p.call(http.MethodGet, "/api/v1/memories/readiness?min_consolidated_threads="+q, nil, http.StatusBadRequest, nil)
		}
		p.call(http.MethodGet, "/api/v1/memories/readiness?min_consolidated_threads=1", nil, http.StatusOK, &got)
		p.call(http.MethodDelete, "/api/v1/memories", nil, http.StatusNoContent, nil)
	})
}

// With memory on and the switch on, a chat run records its thread under the
// Epoch contributor (without writing memory_runs or memory_threads.context)
// and its end queues memory.generate, which runs on the process's worker: the
// pipeline's kinds are registered and the instructions are seeded in the
// owner's cloud space. Auth is the single-tenant local identity.
func TestMemoryGenerateRunsOnWorker(t *testing.T) {
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hello"))
		p := newCompatProcWith(t, db, memoryOn())
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/v1/preferences", map[string]any{"memory_enabled": true}, http.StatusOK, nil)
		p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-mem", "", "remember tabs"))).rest()
		testkit.EventuallyNoError(t, "memory generation to settle", testkit.Patience, func() error {
			var runs, threads, nonEmptyCtx, generate, seeded int64
			err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
				q := query.Of(h)
				if err := q.QueryRow(`SELECT count(*) FROM memory_runs`).Scan(&runs); err != nil {
					return err
				}
				if err := q.QueryRow(`SELECT count(*) FROM memory_threads`).Scan(&threads); err != nil {
					return err
				}
				if err := q.QueryRow(`SELECT count(*) FROM memory_threads WHERE context <> ''`).Scan(&nonEmptyCtx); err != nil {
					return err
				}
				if err := q.QueryRow(`SELECT count(*) FROM work_items WHERE kind = 'memory.generate' AND state = 4`).Scan(&generate); err != nil {
					return err
				}
				return q.QueryRow(`SELECT count(*) FROM files_entries WHERE path = ?`, memorydomain.CloudRoot+"/"+memorydomain.InstructionsFile).Scan(&seeded)
			})
			if err != nil {
				return err
			}
			if runs != 0 || nonEmptyCtx != 0 {
				return fmt.Errorf("legacy memory_runs=%d non_empty_thread_context=%d, want 0", runs, nonEmptyCtx)
			}
			if threads > 1 || generate > 1 || seeded > 1 {
				return fmt.Errorf("threads %d, generate succeeded %d, instructions %d; duplicate work", threads, generate, seeded)
			}
			if threads == 1 && generate == 1 && seeded == 1 {
				return nil
			}
			return fmt.Errorf("threads %d, generate succeeded %d, instructions %d", threads, generate, seeded)
		})
	})
}

// With MemoryDir set and cloud space disabled, memory writes directly to local
// disk (zero files_entries rows), injects the local path without cloud_pull/
// cloud_push guidance, and empties the local directory on DELETE /v1/memories.
// Authenticated (multi-user) deployments refuse a flat local MemoryDir.
func TestMemoryLocalDirWiringAndAuthGuard(t *testing.T) {
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		memDir := filepath.Join(t.TempDir(), "memories")
		if err := os.MkdirAll(memDir, 0o700); err != nil {
			t.Fatal(err)
		}
		summaryPath := filepath.Join(memDir, memorydomain.SummaryFile)
		summary := "v1\n\n## User Profile\nLocal user.\n## User preferences\nPrefer spaces.\n## General Tips\nVerify.\n## What's in Memory\nLocal test.\n"
		if err := os.WriteFile(summaryPath, []byte(summary), 0o600); err != nil {
			t.Fatal(err)
		}

		cfg := memorydomain.DefaultConfig()
		cfg.Enabled = true
		up := fakeoai.New(t, fakeoai.Text("local reply"))
		p := newCompatProcWith(t, db, Options{Memory: cfg, MemoryDir: memDir, DisableCloudSpace: true})
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/v1/preferences", map[string]any{"memory_enabled": true}, http.StatusOK, nil)
		p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-local-1", "", "hello local"))).rest()

		// The upstream prompt received the local summary with memDir as base_path
		// and zero cloud_pull/cloud_push or /cloud/ guidance.
		reqs := up.ChatRequests()
		if len(reqs) != 1 {
			t.Fatalf("upstream requests = %d, want 1", len(reqs))
		}
		body := string(reqs[0].Body)
		if !strings.Contains(body, memDir+"/rollout_summaries/") || !strings.Contains(body, "Prefer spaces.") {
			t.Fatalf("local memory prompt missing %q or summary: %s", memDir, body)
		}
		if strings.Contains(body, "cloud_pull") || strings.Contains(body, "/cloud/.agents/memories") {
			t.Fatalf("local memory prompt leaked cloud guidance: %s", body)
		}

		// Background worker seeds instructions.md on local disk and finishes the
		// no-op consolidation without writing any rows to files_entries.
		instrPath := filepath.Join(memDir, memorydomain.InstructionsFile)
		testkit.EventuallyNoError(t, "local memory instructions and consolidation settle", testkit.Patience, func() error {
			if _, err := os.Stat(instrPath); err != nil {
				return err
			}
			var cloudRows, doneConsolidate int64
			if err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
				q := query.Of(h)
				if err := q.QueryRow(`SELECT count(*) FROM files_entries`).Scan(&cloudRows); err != nil {
					return err
				}
				return q.QueryRow(`SELECT count(*) FROM work_items WHERE kind = 'memory.consolidate' AND state = 4`).Scan(&doneConsolidate)
			}); err != nil {
				return err
			}
			if cloudRows != 0 {
				return fmt.Errorf("files_entries = %d, want 0 when MemoryDir is set", cloudRows)
			}
			if doneConsolidate != 1 {
				return fmt.Errorf("memory.consolidate succeeded = %d, want 1", doneConsolidate)
			}
			return nil
		})

		// DELETE /api/v1/memories empties the local memory directory.
		p.call(http.MethodDelete, "/api/v1/memories", nil, http.StatusNoContent, nil)
		for _, gone := range []string{instrPath, summaryPath} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("file %s still exists after reset: %v", gone, err)
			}
		}

		// Multi-user (authenticated) deployment refuses a flat local MemoryDir.
		authPlan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "compat-root")
		authPlan.Identity = hostdomain.IdentityOIDC
		if _, err := buildStack(t.Context(), db, testKeys(t), authPlan, catalogWith(nil), Options{Memory: cfg, MemoryDir: memDir}); err == nil {
			t.Fatal("buildStack accepted MemoryDir with authenticated identity, want error")
		}
	})
}
