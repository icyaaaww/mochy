package wire

import (
	"context"
	"fmt"
	"net/http"
	"testing"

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

// With memory on and the switch on, a chat run records its use and its
// end queues memory.generate, which runs on the process's worker: the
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
			var runs, generate, seeded int64
			err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
				q := query.Of(h)
				if err := q.QueryRow(`SELECT count(*) FROM memory_runs`).Scan(&runs); err != nil {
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
			if runs > 1 || generate > 1 || seeded > 1 {
				return fmt.Errorf("runs %d, generate succeeded %d, instructions %d; duplicate work", runs, generate, seeded)
			}
			if runs == 1 && generate == 1 && seeded == 1 {
				return nil
			}
			return fmt.Errorf("runs %d, generate succeeded %d, instructions %d", runs, generate, seeded)
		})
	})
}
