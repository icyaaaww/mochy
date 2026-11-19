package data_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob/localfs"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	filesworker "github.com/mochyai/mochy/internal/files/worker"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type pausedCloud struct {
	app.Cloud
	prepared, resume chan struct{}
}

func (c pausedCloud) PrepareWrite(ctx context.Context, owner kernel.OwnerID, path string, data []byte, token string) (app.CloudWrite, error) {
	publish, err := c.Cloud.PrepareWrite(ctx, owner, path, data, token)
	if err != nil {
		return nil, err
	}
	close(c.prepared)
	<-c.resume
	return publish, nil
}

// A reset that finishes after the immutable blob is ready but before its
// entry is published fences the old generate task on both storage engines.
func TestResetDuringGeneratePublication(t *testing.T) {
	matrix.Run(t, append(migrations, filesdata.Migrations()), func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("b", "r", "before reset")
		in, ok := f.claim(app.KindGenerate)
		if !ok {
			t.Fatal("no generate task")
		}
		blobs, err := localfs.New(localfs.Config{Root: t.TempDir()})
		must(t, "blob store", err)
		t.Cleanup(func() { _ = blobs.Close() })
		cfg, err := filesapp.DeploymentConfig(1<<20, time.Minute)
		must(t, "files config", err)
		bind := filesapp.Binder{Rows: filesdata.Bind, Work: f.queue}
		for _, kind := range filesworker.Kinds(filesapp.NewReclaimObject(db, bind, blobs, f.clock, cfg)) {
			must(t, "reclaim kind", f.reg.Register(kind))
		}
		cloud := memorydata.Cloud{
			Lister: filesapp.NewListSpace(db, bind, cfg), Reader: filesapp.NewReadEntry(db, bind, blobs, cfg),
			Writer: filesapp.NewWriteEntry(db, bind, blobs, f.clock, cfg), Deleter: filesapp.NewDeleteEntry(db, bind, f.clock, cfg),
		}
		paused := pausedCloud{Cloud: cloud, prepared: make(chan struct{}), resume: make(chan struct{})}
		svc := app.New(f.cfg, app.Deps{DB: db, Bind: memorydata.Binder(db), Work: f.queue, Cloud: paused, Sources: f.src, Models: f.models, Clock: f.clock})
		done := make(chan workdomain.Outcome, 1)
		go func() { done <- svc.Generate(t.Context(), in) }()
		select {
		case <-paused.prepared:
		case <-time.After(5 * time.Second):
			t.Fatal("generate did not prepare the blob")
		}
		err = svc.Reset(t.Context(), f.owner)
		close(paused.resume)
		must(t, "reset", err)
		select {
		case out := <-done:
			if out.Kind != workdomain.OutcomeSucceeded {
				t.Fatalf("generate: %+v", out)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("generate did not finish")
		}
		files, err := cloud.List(t.Context(), f.owner)
		if err != nil || len(files) != 0 {
			t.Fatalf("old generate republished %s after reset: %v, %v", domain.InstructionsFile, files, err)
		}
	})
}
