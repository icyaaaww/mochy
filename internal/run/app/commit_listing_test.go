package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// One SELECT observes the stream seal and listing from the same snapshot.
func sealedIdle(ctx context.Context, db store.DB) (int, error) {
	ended := 0
	err := db.Read(ctx, func(_ context.Context, s store.Snapshot) error {
		rows, err := query.Of(s).Query(`SELECT e.id, a.body,
 (SELECT COUNT(*) FROM execution_stream s WHERE s.key = e.id AND s.type = ?)
 FROM execution_executions e JOIN activity_entries a ON a.branch=e.branch WHERE e.kind = 'run'`, string(execdomain.ChunkSeal))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, body string
			var seals int
			if err := rows.Scan(&id, &body, &seals); err != nil {
				return err
			}
			var entry struct {
				ActiveRun string `json:"active_run"`
				Ended     int    `json:"ended_runs"`
			}
			if err := json.Unmarshal([]byte(body), &entry); err != nil {
				return err
			}
			if seals > 0 {
				if seals != 1 || entry.ActiveRun != "" || entry.Ended != 1 {
					return fmt.Errorf("sealed %s: seals=%d active=%s ended=%d", id, seals, entry.ActiveRun, entry.Ended)
				}
				ended++
			}
		}
		return rows.Err()
	})
	return ended, err
}

func TestRunFinishedImpliesListIdle(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		n := 1
		if d.DB.Engine() == store.EnginePG {
			n = 200
		}
		plans := make([]runapp.RunEndPlan, n)
		for i := range n {
			w, in := claimed(t, d, fmt.Sprintf("listing-%d", i), time.Minute)
			open(t, d, w)
			if item := listed(t, d, w.Branch); item.ActiveRun == nil {
				t.Fatal("admitted message did not list running")
			}
			plans[i] = endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		}
		done := make(chan error, 1)
		go func() {
			for _, p := range plans {
				if err := d.EndRun(t.Context(), p); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				if ended, err := sealedIdle(t.Context(), d.DB); err != nil || ended != n {
					t.Fatalf("ended %d/%d: %v", ended, n, err)
				}
				return
			default:
				if _, err := sealedIdle(t.Context(), d.DB); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}
