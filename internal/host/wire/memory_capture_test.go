package wire

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	capturedomain "github.com/mochyai/mochy/internal/capture/domain"
	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/data/llm"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestMemoryCallsRecordEachAttemptWhenConsented(t *testing.T) {
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t)
		up.SetModels("memory-model")
		plan, err := hostdomain.Plan(hostdomain.BinaryServer, hostdomain.RawConfig{
			Form: hostdomain.FormSingle, DSN: "sqlite:unused", BlobDir: t.TempDir(), ExperienceBlobDir: t.TempDir(),
			Listen: "127.0.0.1:0", RootKey: kernel.NewSecret("memory-capture-root"), Timings: hostdomain.DefaultTimings(),
		})
		if err != nil {
			t.Fatal(err)
		}
		deploy := &DeployConfig{DefaultModel: "memory-model", Channels: []DeployChannel{{
			ID: "memory-channel", Format: "openai", BaseURL: up.URL(), Key: kernel.NewSecret("test-key"),
			Models: []DeployBinding{{ID: "memory-model"}},
		}}}
		s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), Options{
			Deploy: deploy, RetryBackoff: func(int) time.Duration { return 0 },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.releaseBlob)
		cacheCtx, stopCache := context.WithCancel(t.Context())
		cacheDone := make(chan struct{})
		go func() {
			s.Capture.Cache.Run(cacheCtx)
			close(cacheDone)
		}()
		t.Cleanup(func() { stopCache(); <-cacheDone })
		models := llm.Models{Router: s.Model.Router, Catalog: s.Model.Models}
		const owner kernel.OwnerID = "memory-owner"
		var lease kernel.LeaseRef
		if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
			var err error
			lease, err = storetest.Take(t, db, tx, "memory-call")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		call := memoryapp.Call{Owner: owner, Model: "memory-model", Lease: lease}
		for _, on := range []bool{true, false} {
			if _, err := s.Capture.Consent.Set(t.Context(), kernel.Principal{Owner: owner}, on); err != nil {
				t.Fatal(err)
			}
			up.Enqueue(fakeoai.Fail(http.StatusInternalServerError, "try again"), fakeoai.Text("extracted"), fakeoai.Text("consolidated"))
			if got, err := models.Extract(t.Context(), call, "Extract memories", []string{"input"}); err != nil || got != "extracted" {
				t.Fatalf("Extract = %q, %v", got, err)
			}
			if err := models.Consolidate(t.Context(), call, memorydomain.NewWorkspace(nil), "Consolidate memories"); err != nil {
				t.Fatal(err)
			}
			probe, err := s.Model.Probe.Probe(t.Context(), owner, modelapp.ProbeTarget{
				Scope: modeldomain.OwnerScope(owner), Draft: &modelapp.ProbeDraft{BaseURL: up.URL(), Key: kernel.NewSecret("test-key"),
					Location: modeldomain.Location{Kind: egressdomain.LocationServer}},
			})
			if err != nil || probe.ModelsError != nil || len(probe.Models) != 1 {
				t.Fatalf("probe = %+v, %v", probe, err)
			}
		}
		// Closing waits for every sealed call, so the absence assertions do
		// not rely on waiting for a guessed recording delay.
		if err := s.Capture.Recorder.Close(); err != nil {
			t.Fatal(err)
		}
		rows, _, err := s.Capture.Recordings.Store.List(t.Context(), capturedomain.CaptureQuery{Source: capturedomain.SourceServer})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 {
			t.Fatalf("%d recordings, want the opted-in extraction's two attempts and consolidation's one: %+v", len(rows), rows)
		}
		runs := map[string]int{}
		for _, row := range rows {
			if row.UserID != string(owner) || !strings.HasPrefix(row.RunID, "memory_") || row.Model == "" {
				t.Fatalf("recording identity %+v", row)
			}
			runs[row.RunID]++
		}
		if len(runs) != 2 {
			t.Fatalf("run attempts %v; want two internal runs, one with two attempts", runs)
		}
	})
}
