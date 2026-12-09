package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestMemoryMaintenanceRunHiddenAndNoParentDelivery verifies that a
// KindMemoryMaintenance run:
//   - admits as a root run with no parent lineage,
//   - writes zero rows into activity_entries (hidden from both SessionEntries
//     and SessionReads.List/Read),
//   - is excluded from Queries.ListActiveRuns,
//   - delivers RunEnded with KindMemoryMaintenance and Succeeded without
//     enqueueing a branch wake job.
func TestMemoryMaintenanceRunHiddenAndNoParentDelivery(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		var ended []rundomain.RunEnded
		d.RunEnded = []runapp.OnRunEnded{func(_ context.Context, _ store.Tx, e rundomain.RunEnded) error {
			ended = append(ended, e)
			return nil
		}}

		body, err := agentapp.EncodeRunConfig(agentdomain.RunConfig{
			Source:       agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: rundomain.MaintenancePresetID},
			Model:        "mem-model",
			Mode:         agentdomain.ModeAgent,
			Instructions: "maintain memory",
			Hidden:       true,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		snap := rundomain.ConfigSnapshot{Body: body, Mode: agentdomain.ModeAgent}

		adm := runapp.NewAdmission(d.Runs, d.Stores.Conversation, nil, d.Stores, nil, nil)
		plan, err := adm.PlanHidden(ctx, kernel.Principal{Owner: owner}, runapp.AdmitHiddenInput{
			Key:     "mem-maint-1",
			Kind:    rundomain.KindMemoryMaintenance,
			Message: text("extract recent turns"),
			Config:  snap,
		})
		if err != nil {
			t.Fatalf("PlanHidden: %v", err)
		}
		var out runapp.AdmitOutput
		if err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			out, err = adm.AdmitIn(ctx, tx, kernel.Principal{Owner: owner}, plan)
			return err
		}); err != nil {
			t.Fatalf("AdmitIn: %v", err)
		}
		if out.Run == "" || out.Tree == "" || out.Branch == "" {
			t.Fatalf("AdmitIn returned incomplete output: %+v", out)
		}

		// Root run with KindMemoryMaintenance and no parent lineage.
		rec, err := d.Runs.Get(ctx, out.Run)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Kind != rundomain.KindMemoryMaintenance || rec.Lineage.Parent != nil || rec.Lineage.Root != rec.ID {
			t.Fatalf("record = %+v, want root KindMemoryMaintenance", rec)
		}

		// Excluded from active run listings.
		active, err := runapp.NewQueries(d.Runs).ListActiveRuns(ctx, kernel.Principal{Owner: owner}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(active) != 0 {
			t.Fatalf("ListActiveRuns leaked maintenance run: %+v", active)
		}

		// Zero rows in activity_entries and SessionReads.
		actStore := activitydata.New(d.DB)
		var rows []actapp.SessionEntry
		if err := d.DB.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
			var err error
			rows, err = actStore.SessionEntries(sn, actapp.SessionPage{Owner: owner, Limit: 20})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 0 {
			t.Fatalf("activity_entries leaked maintenance branch: %+v", rows)
		}
		reads := sessionReads(d)
		listed, err := reads.List(ctx, owner, runapp.ListSessionOptions{Mode: "recent"})
		if err != nil {
			t.Fatal(err)
		}
		if sess := listed["sessions"].([]runapp.SessionSummary); len(sess) != 0 {
			t.Fatalf("SessionReads.List leaked maintenance branch: %+v", sess)
		}
		if _, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: out.Branch}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("SessionReads.Read on maintenance branch err = %v, want ErrBranchNotFound", err)
		}

		// Claim the run.attempt work item and end the maintenance run.
		in := claim(t, d, out.Run, time.Minute)
		p := endPlan(t, d, out.Run, in.Lease, rundomain.Completed())
		if err := d.EndRun(ctx, p); err != nil {
			t.Fatalf("EndRun: %v", err)
		}

		// RunEnded carries KindMemoryMaintenance and Succeeded=true.
		if len(ended) != 1 {
			t.Fatalf("RunEnded calls = %d, want 1", len(ended))
		}
		want := rundomain.RunEnded{
			Run:       out.Run,
			Owner:     owner,
			Branch:    out.Branch,
			Kind:      rundomain.KindMemoryMaintenance,
			Model:     "mem-model",
			Succeeded: true,
			Hidden:    true,
			Source:    agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: rundomain.MaintenancePresetID},
		}
		if ended[0] != want {
			t.Fatalf("RunEnded = %+v, want %+v", ended[0], want)
		}

		// No run.wake work item was enqueued for the hidden branch.
		wakeKey := workdomain.DedupeKey(runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: out.Branch}.DedupeKey())
		if _, _, err := d.Work.Get(ctx, workapp.RefKey(runapp.KindWake, wakeKey)); !errors.Is(err, workapp.ErrNotFound) {
			t.Fatalf("expected no run.wake item for maintenance branch, got err = %v", err)
		}
	})
}

// KindUser with RunConfig.Hidden == true obeys the same hidden-run projection
// and listing rules via runapp.RecordProps as KindMemoryMaintenance.
func TestHiddenUserRunConfigPropertiesAndProjection(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		body, err := agentapp.EncodeRunConfig(agentdomain.RunConfig{
			Model:        "mem-model",
			Mode:         agentdomain.ModeAgent,
			Instructions: "hidden generic run",
			Hidden:       true,
			Source:       agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: agentdomain.PresetID(rundomain.MaintenancePresetID)},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		snap := rundomain.ConfigSnapshot{Body: body, Mode: agentdomain.ModeAgent}
		runID := kernel.RunID("r-hidden-user")
		treeID := kernel.TreeID("t-hidden-user")
		brID := kernel.BranchID("b-hidden-user")
		plan := runapp.AdmissionPlan{
			Owner:      owner,
			Tree:       treeID,
			Branch:     brID,
			RootBranch: brID,
			Key:        "hidden-user-1",
			Target:     rundomain.NewTree(),
			Message:    text("hidden task"),
			Run: &rundomain.Record{
				ID:         runID,
				Owner:      owner,
				Tree:       treeID,
				Branch:     brID,
				Kind:       rundomain.KindUser,
				Lineage:    rundomain.Lineage{Root: runID},
				Config:     snap,
				AdmitKey:   "hidden-user-1",
				AdmittedAt: d.Clock.Now(),
			},
		}
		if _, err := d.Stores.Admit(ctx, plan); err != nil {
			t.Fatalf("Admit hidden KindUser: %v", err)
		}
		rec, err := d.Runs.Get(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if !runapp.RecordProps(ctx, nil, rec).Hidden {
			t.Fatalf("RecordProps(hidden KindUser).Hidden = false, want true")
		}
		active, err := runapp.NewQueries(d.Runs).ListActiveRuns(ctx, kernel.Principal{Owner: owner}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(active) != 0 {
			t.Fatalf("ListActiveRuns leaked hidden KindUser run: %+v", active)
		}
		actStore := activitydata.New(d.DB)
		var rows []actapp.SessionEntry
		if err := d.DB.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
			var rerr error
			rows, rerr = actStore.SessionEntries(sn, actapp.SessionPage{Owner: owner, Limit: 20})
			return rerr
		}); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 0 {
			t.Fatalf("activity_entries leaked hidden KindUser branch: %+v", rows)
		}
	})
}
