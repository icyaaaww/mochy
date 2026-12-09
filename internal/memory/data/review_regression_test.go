package data_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/blob/localfs"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdata "github.com/mochyai/mochy/internal/conversation/data"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	filesworker "github.com/mochyai/mochy/internal/files/worker"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modelsql "github.com/mochyai/mochy/internal/model/data/sql"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type failingModelDefaultsRepo struct{ err error }

func (r failingModelDefaultsRepo) Materialized(context.Context, kernel.OwnerID) (bool, error) {
	return true, nil
}
func (r failingModelDefaultsRepo) Materialize(context.Context, kernel.OwnerID, modelapp.Seed) (bool, error) {
	return false, nil
}
func (r failingModelDefaultsRepo) ModelByKey(context.Context, modeldomain.Scope, string) (*modeldomain.CatalogModel, error) {
	return nil, r.err
}

// DefaultModel resolves user agent presets (first text-capable preset) before
// deployment defaults so desktop and self-hosted deployments without a deploy
// default_model still resolve a model, and propagates store errors rather than
// swallowing them.
func TestDefaultModelUserPresetFallbackAndErrorPropagation(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{
		agentsql.Migrations(), modelsql.Migrations(),
		memorydata.Migrations(), workdata.Migrations(),
	}
	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		clk := logicalclock.New(start)
		agentStore := agentsql.New(db, clk)
		dep := modelapp.NewDeployment("", []modelapp.DefaultModel{
			{ID: "img-only", Name: "Image", ContextWindow: 4096, Caps: modeldomain.Capabilities{Modalities: modeldomain.Modalities{Out: []modeldomain.Modality{modeldomain.ModalityImage}}}},
			{ID: "text-preset-model", Name: "Text", ContextWindow: 128000, Caps: modeldomain.Capabilities{Modalities: modeldomain.Modalities{Out: []modeldomain.Modality{modeldomain.ModalityText}}}},
		}, nil, nil)
		defaults := modelapp.NewDefaults(dep.Defaults, modelsql.NewSettings(db))
		catalog := modelapp.NewCatalog(modelsql.NewCatalog(db), modelsql.NewChannels(db), modelsql.NewRoutes(db), modelapp.WithDefaults(defaults))

		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Agents = agentapp.NewListAgents(agentStore)
			d.Models = catalog
			return d
		}, func(c *domain.Config) {
			c.ConsolidationModel = ""
			c.ExtractModel = ""
		})

		// First preset uses non-text model; second preset uses text model.
		p1, _, err := agentdomain.NewPreset(f.owner, "p-img", agentdomain.Spec{Name: "Image Preset", Mode: agentdomain.ModeAgent, Model: "img-only"})
		must(t, "new preset 1", err)
		_, err = agentStore.Create(ctx, p1)
		must(t, "save preset 1", err)
		p2, _, err := agentdomain.NewPreset(f.owner, "p-txt", agentdomain.Spec{Name: "Text Preset", Mode: agentdomain.ModeAgent, Model: "text-preset-model"})
		must(t, "new preset 2", err)
		_, err = agentStore.Create(ctx, p2)
		must(t, "save preset 2", err)

		got, err := f.svc.DefaultModel(ctx, f.owner)
		must(t, "DefaultModel preset fallback", err)
		if got != "text-preset-model" {
			t.Fatalf("DefaultModel = %q, want %q", got, "text-preset-model")
		}

		// Store failure from ModelDefaults must propagate instead of returning ("", nil).
		boom := errors.New("db unavailable")
		fErr := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.ModelDefaults = modelapp.NewDefaults(modelapp.DeploymentDefaults{DefaultModel: "deploy-model"}, failingModelDefaultsRepo{err: boom})
			return d
		}, func(c *domain.Config) {
			c.ConsolidationModel = ""
			c.ExtractModel = ""
		})
		if _, err := fErr.svc.DefaultModel(ctx, fErr.owner); !errors.Is(err, boom) {
			t.Fatalf("DefaultModel with failing store err = %v, want %v", err, boom)
		}
	})
}

// Upgrading desktop users with no custom presets and no deployment default
// retain their historical memory_state.last_tool_model via one-shot seeding
// into memory_settings.model on both epoch == 0 and epoch > 0 without ever
// overwriting explicit user choices or re-seeding after clearing.
func TestOneShotLegacyLastToolModelSeed(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		settingsSvc := app.NewSettingsService(db, memorydata.Binder(db))

		for _, afterReset := range []bool{false, true} {
			f := newFx(t, db, func(c *domain.Config) {
				c.ConsolidationModel = ""
				c.ExtractModel = ""
			})
			f.enable(true)
			var epoch int64
			if afterReset {
				must(t, "reset before seed", f.svc.Reset(ctx, f.owner))
				epoch = 1
			}
			// Simulate historical memory_state.last_tool_model left over from prior release.
			must(t, "seed last_tool_model", db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
				if err := memorydata.Binder(db)(tx).V2.LockScope(f.owner, domain.DefaultScopeID); err != nil {
					return err
				}
				_, err := query.Of(tx).Exec(
					`UPDATE memory_state SET last_tool_model = ? WHERE owner = ? AND scope_id = ?`,
					"legacy-desktop-model", string(f.owner), domain.DefaultScopeID,
				)
				return err
			}))

			payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: epoch})
			must(t, "encode maintain", err)
			if out := f.svc.Maintain(ctx, workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
				t.Fatalf("Maintain(afterReset=%v) = %+v, want succeeded", afterReset, out)
			}
			got, err := settingsSvc.Get(ctx, kernel.Principal{Owner: f.owner})
			must(t, "get seeded settings", err)
			if got.Model() != "legacy-desktop-model" {
				t.Fatalf("afterReset=%v seeded model = %q, want %q", afterReset, got.Model(), "legacy-desktop-model")
			}

			// Clearing model explicitly must NOT re-seed on subsequent Maintain.
			empty := ""
			_, err = settingsSvc.Set(ctx, kernel.Principal{Owner: f.owner}, nil, &empty)
			must(t, "clear model", err)
			if out := f.svc.Maintain(ctx, workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
				t.Fatalf("second Maintain(afterReset=%v) = %+v, want succeeded", afterReset, out)
			}
			got2, err := settingsSvc.Get(ctx, kernel.Principal{Owner: f.owner})
			must(t, "get cleared settings", err)
			if got2.Model() != "" {
				t.Fatalf("afterReset=%v re-seeded cleared model = %q, want empty", afterReset, got2.Model())
			}
		}

		// An explicit user choice must never be overwritten by last_tool_model.
		fExp := newFx(t, db, func(c *domain.Config) {
			c.ConsolidationModel = ""
			c.ExtractModel = ""
		})
		fExp.enable(true)
		explicit := "user-chosen-model"
		_, err := settingsSvc.Set(ctx, kernel.Principal{Owner: fExp.owner}, nil, &explicit)
		must(t, "set explicit model", err)
		must(t, "seed last_tool_model on explicit", db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			if err := memorydata.Binder(db)(tx).V2.LockScope(fExp.owner, domain.DefaultScopeID); err != nil {
				return err
			}
			_, err := query.Of(tx).Exec(
				`UPDATE memory_state SET last_tool_model = ? WHERE owner = ? AND scope_id = ?`,
				"legacy-other", string(fExp.owner), domain.DefaultScopeID,
			)
			return err
		}))
		pExp, err := json.Marshal(app.Task{Owner: fExp.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "encode explicit maintain", err)
		if out := fExp.svc.Maintain(ctx, workapp.AttemptInput{Payload: pExp}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain explicit = %+v, want succeeded", out)
		}
		gotExp, err := settingsSvc.Get(ctx, kernel.Principal{Owner: fExp.owner})
		must(t, "get explicit settings", err)
		if gotExp.Model() != explicit {
			t.Fatalf("explicit model overwritten: got %q, want %q", gotExp.Model(), explicit)
		}
	})
}

// When A -> B (legacy-disabled) -> C (forked from an inherited message of A
// while on B), C's WriteView.Path is [A, C] and skips B, but its physical
// conv_branches.parent is B. Both MigrateLegacy (existing open cursor) and
// OnRunEnded (new cursor creation) must mark C/D closed so no content from a
// descendant of a disabled branch enters memory extraction.
func TestDisabledPhysicalParentForkPrivacy(t *testing.T) {
	t.Parallel()
	allMigs := []store.Migrations{convdata.Migrations(), memorydata.Migrations(), workdata.Migrations()}
	matrix.Run(t, allMigs, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		st := convdata.New(db, wire.NewRegistry())
		convSvc := convapp.NewService(st.Bind, st)

		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Conv = convSvc
			return d
		})
		f.enable(true)

		tree := kernel.TreeID("t-phys-" + uniq())
		bA := kernel.BranchID("b-a-" + uniq())
		bB := kernel.BranchID("b-b-" + uniq())
		bC := kernel.BranchID("b-c-" + uniq())
		bD := kernel.BranchID("b-d-" + uniq())

		heldA, relA := db.Process().Hold(ctx, kernel.WriterKey(bA))
		defer relA()
		heldB, relB := db.Process().Hold(ctx, kernel.WriterKey(bB))
		defer relB()

		nA := kernel.NodeID("n-a-" + uniq())
		must(t, "seed A and fork B", db.InTx(heldA, func(ctx context.Context, tx store.Tx) error {
			r := st.Bind(tx, noopFacts{})
			if err := convapp.NewOpenRoot().Do(ctx, r, f.owner, tree, bA, f.clock.Now()); err != nil {
				return err
			}
			lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(bA))
			if err != nil {
				return err
			}
			if _, _, err := convapp.NewAppendEntries().Do(ctx, r, bA, 1, &lease, []wire.Entry{
				wire.Node{ID: nA, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "msg on A"}}},
			}); err != nil {
				return err
			}
			_, _, err = convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: f.owner, Parent: bA, At: nA, Kind: wire.BranchUser, Child: bB, Time: f.clock.Now(),
			})
			return err
		}))
		// Fork C and D from B, targeting A's inherited message nA: physical
		// parent is B while timeline WriteView.Path is [A, C] / [A, D].
		must(t, "fork C and D from B at nA", db.InTx(heldB, func(ctx context.Context, tx store.Tx) error {
			r := st.Bind(tx, noopFacts{})
			if _, _, err := convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: f.owner, Parent: bB, At: nA, Kind: wire.BranchUser, Child: bC, Time: f.clock.Now(),
			}); err != nil {
				return err
			}
			_, _, err := convapp.NewForkBranch().Do(ctx, r, convapp.ForkInput{
				Owner: f.owner, Parent: bB, At: nA, Kind: wire.BranchUser, Child: bD, Time: f.clock.Now(),
			})
			return err
		}))

		// Verify test precondition: WriteView.Path of C skips B.
		must(t, "check C WriteView.Path skips B", convSvc.View(ctx, func(vctx context.Context, r convapp.Reads) error {
			v, err := r.Branches().WriteView(vctx, bC)
			if err != nil {
				return err
			}
			for _, seg := range v.Path {
				if seg.Branch == bB {
					t.Fatalf("expected WriteView.Path of %s to skip %s, got %+v", bC, bB, v.Path)
				}
			}
			return nil
		}))

		// Mark B legacy-disabled in memory_threads and seed an already-open cursor for C.
		must(t, "restore disabled B", app.NewRestore(db, memorydata.Binder(db), f.clouds).Do(ctx, app.RestoredState{
			Owner:   f.owner,
			Threads: []app.Thread{{Owner: f.owner, Branch: bB, Source: "src-b", Mode: app.ModeDisabled}},
		}))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.ScheduleBranchDue(f.owner, domain.DefaultScopeID, bC, f.clock.Now())
			return err
		})

		// 1. Existing open cursor on C must be closed by MigrateLegacy.
		must(t, "MigrateLegacy", f.svc.MigrateLegacy(ctx, f.owner, domain.DefaultScopeID, 0))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			cur, ok, err := r.V2.GetCursor(f.owner, domain.DefaultScopeID, bC)
			if err != nil || !ok || !cur.Closed {
				t.Fatalf("existing cursor C after MigrateLegacy = (%+v, ok=%v, err=%v), want Closed=true", cur, ok, err)
			}
			return nil
		})

		// 2. New cursor on D created via OnRunEnded (ensureCursorIn) must start Closed=true.
		must(t, "OnRunEnded on D", db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			return f.svc.OnRunEnded(txCtx, tx, rundomain.RunEnded{
				Owner: f.owner, Branch: bD, Run: "r-d", Kind: rundomain.KindUser, Succeeded: true,
			})
		}))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			cur, ok, err := r.V2.GetCursor(f.owner, domain.DefaultScopeID, bD)
			if err != nil || !ok || !cur.Closed {
				t.Fatalf("new cursor D after OnRunEnded = (%+v, ok=%v, err=%v), want Closed=true", cur, ok, err)
			}
			return nil
		})

		// 3. Even after Reset (epoch > 0), an existing open due cursor on C
		// left over under disabled physical parent B must be closed by normal
		// Maintain before any due cursor dispatch.
		must(t, "reset scope", f.svc.Reset(ctx, f.owner))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.ScheduleBranchDue(f.owner, domain.DefaultScopeID, bC, f.clock.Now())
			return err
		})
		pReset, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 1})
		must(t, "encode epoch 1 maintain", err)
		if out := f.svc.Maintain(ctx, workapp.AttemptInput{Payload: pReset}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain at epoch 1 = %+v, want succeeded", out)
		}
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			cur, ok, err := r.V2.GetCursor(f.owner, domain.DefaultScopeID, bC)
			if err != nil || !ok || !cur.Closed || cur.DueAt != nil {
				t.Fatalf("post-Reset cursor C after Maintain = (%+v, ok=%v, err=%v), want Closed=true DueAt=nil", cur, ok, err)
			}
			return nil
		})
	})
}

// syncAndLoadCardStats seeds missing created_at (falling back to now on zero
// ModTime), prunes genuinely stale orphans older than listedAt, NEVER prunes a
// concurrent card created and touched after Cloud.List began, and joins
// case-variant stats rows on Desktop in both RefreshSummary and self-heal.
func TestSyncAndLoadCardStatsSeedingCaseFoldAndConcurrentOrphanSafety(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		hook := &afterListHookCloud{Cloud: local}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = hook
			return d
		})
		f.enable(true)

		t0 := f.clock.Now()
		// Seed a genuinely stale orphan row created BEFORE listedAt.
		orphanRel := domain.GlobalCardsPrefix + "gone.md"
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SeedCardCreatedAt(f.owner, domain.DefaultScopeID, map[string]time.Time{
				orphanRel: t0.Add(-10 * time.Minute),
			})
		})

		// Seed a real card whose existing stats row uses different casing (Desktop case-fold).
		diskCard := domain.GlobalCardsPrefix + "note.md"
		caseVariant := domain.GlobalCardsPrefix + "Note.md"
		raw, err := domain.FormatCard(domain.Card{
			ID: "c-note", Title: "Note", Summary: "Case-folded card.",
			Origin: domain.OriginBackground, UpdatedAt: t0, Body: "body",
		})
		must(t, "format note", err)
		must(t, "write note", local.Write(ctx, f.owner, diskCard, raw, ""))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.TouchCardUsed(f.owner, domain.DefaultScopeID, caseVariant, t0.Add(time.Minute), t0)
		})

		// Verify InitCreatedAt zero ModTime fallback directly.
		if got := domain.InitCreatedAt(t0, time.Time{}); !got.Equal(t0) {
			t.Fatalf("InitCreatedAt(t0, zero) = %v, want %v", got, t0)
		}

		// Advance clock before Refresh and inject two concurrent cards AFTER
		// Cloud.List returns:
		//  - concurrentCard with timestamp T > list time;
		//  - lockWaitCard simulating a Read that recorded StartedAt = T0 < list
		//    time while waiting on a writer's file lock and committed after List.
		// Neither may be pruned, while stale orphanRel (unchanged since before
		// Cloud.List) MUST be pruned.
		f.clock.AdvanceTo(t0.Add(2 * time.Minute))
		concurrentCard := domain.GlobalCardsPrefix + "concurrent.md"
		lockWaitCard := domain.GlobalCardsPrefix + "lockwait.md"
		tConcurrent := t0.Add(3 * time.Minute)
		tBeforeList := t0.Add(-time.Minute)
		hook.mu.Lock()
		hook.onAfterList = func() {
			cRaw, _ := domain.FormatCard(domain.Card{
				ID: "c-conc", Title: "Concurrent", Summary: "Created after List.",
				Origin: domain.OriginExplicit, UpdatedAt: tConcurrent, Body: "fresh",
			})
			_ = local.Write(ctx, f.owner, concurrentCard, cRaw, "")
			lwRaw, _ := domain.FormatCard(domain.Card{
				ID: "c-lw", Title: "LockWait", Summary: "Read started before List.",
				Origin: domain.OriginExplicit, UpdatedAt: tBeforeList, Body: "lockwait",
			})
			_ = local.Write(ctx, f.owner, lockWaitCard, lwRaw, "")
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				if err := r.V2.TouchCardUsed(f.owner, domain.DefaultScopeID, concurrentCard, tConcurrent, tConcurrent); err != nil {
					return err
				}
				return r.V2.TouchCardUsed(f.owner, domain.DefaultScopeID, lockWaitCard, tBeforeList, tBeforeList)
			})
		}
		hook.mu.Unlock()

		must(t, "RefreshSummary", f.svc.RefreshSummary(ctx, f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0))

		stats := listStatsMap(t, f)
		if _, exists := stats[orphanRel]; exists {
			t.Fatalf("stale orphan %s should have been pruned, still present: %+v", orphanRel, stats[orphanRel])
		}
		if st, ok := stats[concurrentCard]; !ok || st.LastUsedAt == nil || !st.LastUsedAt.Equal(tConcurrent) {
			t.Fatalf("concurrent card %s stats lost during Refresh: (%+v, ok=%v)", concurrentCard, st, ok)
		}
		if st, ok := stats[lockWaitCard]; !ok || st.LastUsedAt == nil || !st.LastUsedAt.Equal(tBeforeList) {
			t.Fatalf("lock-wait card %s (StartedAt < list time) stats lost during Refresh: (%+v, ok=%v)", lockWaitCard, st, ok)
		}
		if _, ok := stats[diskCard]; !ok {
			t.Fatalf("live card %s was not seeded in stats: %+v", diskCard, stats)
		}
	})
}

// FirstEnable cold-start backfill registers recent visible non-delegated
// branches and clears the pending marker in the same Tx, skips when prior
// legacy consolidation exists, and post-Reset Maintain skips v1 tables unless
// Restore explicitly marks a pending import.
func TestRunPendingBackfillAndResetMigrationIsolation(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{
		activitydata.Migrations(), convdata.Migrations(),
		memorydata.Migrations(), workdata.Migrations(),
	}
	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		act := activitydata.New(db)
		convStore := convdata.New(db, wire.NewRegistry())
		convSvc := convapp.NewService(convStore.Bind, convStore)
		reads := runapp.SessionReads{
			DB:           db,
			Activity:     actapp.NewGetSessions(act.SessionEntries),
			Conversation: convSvc,
		}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Conv = convSvc
			d.Sessions = &reads
			return d
		})
		f.enable(true)

		now := f.clock.Now()
		// Seed 1 visible user branch and 1 delegated branch in activity.
		must(t, "seed activity", db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			e := act.Bind(tx).Entries
			if err := e.Put(txCtx, actdomain.Entry{
				Owner: f.owner, Tree: "t-u", Branch: "b-hist-user", Title: "user", Listed: true,
				Origin: actdomain.OriginUser, LastActivityAt: now.Add(-time.Hour),
			}); err != nil {
				return err
			}
			return e.Put(txCtx, actdomain.Entry{
				Owner: f.owner, Tree: "t-u", Branch: "b-hist-del", Title: "del", Listed: true,
				Origin: actdomain.OriginDelegation, LastActivityAt: now.Add(-30 * time.Minute),
			})
		}))

		// First foreground OnRunEnded triggers FirstEnable + durable backfill marker.
		must(t, "first foreground OnRunEnded", db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			return f.svc.OnRunEnded(txCtx, tx, rundomain.RunEnded{
				Owner: f.owner, Branch: "b-trigger", Run: "r-1", Kind: rundomain.KindUser, Succeeded: true,
			})
		}))
		// Run Maintain: backfill must register b-hist-user (not b-hist-del) and clear marker.
		payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "encode maintain task", err)
		out := f.svc.Maintain(ctx, workapp.AttemptInput{Payload: payload})
		if out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain outcome = %+v, want succeeded", out)
		}
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			if _, ok, err := r.V2.GetCursor(f.owner, domain.DefaultScopeID, "b-hist-user"); err != nil || !ok {
				t.Fatalf("backfill missed b-hist-user: ok=%v err=%v", ok, err)
			}
			if _, ok, err := r.V2.GetCursor(f.owner, domain.DefaultScopeID, "b-hist-del"); err != nil || ok {
				t.Fatalf("backfill wrongly registered delegated b-hist-del: ok=%v err=%v", ok, err)
			}
			if pending, err := r.V2.Migrated(f.owner, domain.DefaultScopeID, "sys:backfill_pending"); err != nil || pending {
				t.Fatalf("backfill marker not cleared: pending=%v err=%v", pending, err)
			}
			return nil
		})

		// When prior legacy consolidation already exists (hasPrior=true),
		// FirstEnable backfill skips registering historical branches and clears the marker.
		fPrior := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Conv = convSvc
			d.Sessions = &reads
			return d
		})
		fPrior.enable(true)
		must(t, "seed prior activity", db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			return act.Bind(tx).Entries.Put(txCtx, actdomain.Entry{
				Owner: fPrior.owner, Tree: "t-prior", Branch: "b-prior-hist", Title: "prior", Listed: true,
				Origin: actdomain.OriginUser, LastActivityAt: now.Add(-time.Hour),
			})
		}))
		fPrior.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			if err := r.State.LockUser(fPrior.owner); err != nil {
				return err
			}
			return r.State.Restore(app.RestoredState{
				Owner:          fPrior.owner,
				MaxThreadCount: 3,
			})
		})
		must(t, "first enable on fPrior", db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			return fPrior.svc.OnRunEnded(txCtx, tx, rundomain.RunEnded{
				Owner: fPrior.owner, Branch: "b-prior-trig", Run: "r-prior", Kind: rundomain.KindUser, Succeeded: true,
			})
		}))
		pPrior, err := json.Marshal(app.Task{Owner: fPrior.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "encode fPrior maintain", err)
		if out := fPrior.svc.Maintain(ctx, workapp.AttemptInput{Payload: pPrior}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("fPrior Maintain = %+v, want succeeded", out)
		}
		fPrior.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			if _, ok, err := r.V2.GetCursor(fPrior.owner, domain.DefaultScopeID, "b-prior-hist"); err != nil || ok {
				t.Fatalf("hasPrior should skip registering b-prior-hist: ok=%v err=%v", ok, err)
			}
			if pending, err := r.V2.Migrated(fPrior.owner, domain.DefaultScopeID, "sys:backfill_pending"); err != nil || pending {
				t.Fatalf("hasPrior did not clear backfill marker: pending=%v err=%v", pending, err)
			}
			return nil
		})

		// Reset bumps epoch to 1. Simulate a stale v1 stage-1 output row left
		// over (e.g. from a rollback window) WITHOUT Restore setting restore_pending:
		// Maintain/Refresh at epoch 1 MUST NOT resurrect it.
		must(t, "reset", f.svc.Reset(ctx, f.owner))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.State.Restore(app.RestoredState{
				Owner: f.owner,
				Outputs: []app.RestoredOutput{{
					ThreadID: "stale-v1", Summary: "should not resurrect", GeneratedAt: now.Unix(),
				}},
			})
		})
		p1, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 1})
		must(t, "encode refresh epoch 1", err)
		if out := f.svc.Refresh(ctx, workapp.AttemptInput{Payload: p1}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Refresh at epoch 1 = %+v, want succeeded", out)
		}
		listed, err := f.clouds.List(ctx, f.owner)
		must(t, "list after epoch-1 refresh", err)
		for p := range listed {
			if strings.Contains(p, "legacy-s1-stale-v1") {
				t.Fatalf("post-Reset Refresh resurrected legacy stage-1 output %s without Restore", p)
			}
		}

		// Now an explicit Restore sets restorePendingKey; Refresh at epoch 1 MUST migrate it.
		must(t, "explicit Restore after Reset", app.NewRestore(db, memorydata.Binder(db), f.clouds).Do(ctx, app.RestoredState{
			Owner: f.owner,
			Outputs: []app.RestoredOutput{{
				ThreadID: "imported-after-reset", Summary: "restored memory fact", GeneratedAt: now.Unix(),
			}},
		}))
		if out := f.svc.Refresh(ctx, workapp.AttemptInput{Payload: p1}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Refresh after Restore = %+v, want succeeded", out)
		}
		listed2, err := f.clouds.List(ctx, f.owner)
		must(t, "list after restore refresh", err)
		foundImported := slices.ContainsFunc(slices.Sorted(maps.Keys(listed2)), func(p string) bool {
			return strings.Contains(p, "legacy-s1-imported-after-reset")
		})
		if !foundImported {
			t.Fatalf("explicit Restore output was not migrated after Reset: listed=%v", listed2)
		}
	})
}

// Cloud foreground card write (files WriteEntry.Put with PathPolicy.Commit
// enqueueing KindRefresh in the same Tx) racing concurrently with Reset
// (Cloud.DeleteIn under LockScope) must never deadlock on SQLite or PostgreSQL
// and must converge cleanly with reset_epoch advanced.
func TestCloudWriteCommitVsResetDeleteInRace(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{filesdata.Migrations(), memorydata.Migrations(), workdata.Migrations()}
	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		blobs, err := localfs.New(localfs.Config{Root: t.TempDir()})
		must(t, "localfs.New", err)
		t.Cleanup(func() { _ = blobs.Close() })
		cfg, err := filesapp.DeploymentConfig(1<<20, time.Minute)
		must(t, "filesapp.DeploymentConfig", err)

		var (
			f      *fx
			writer *filesapp.WriteEntry
		)
		f = newFxWith(t, db, func(d app.Deps) app.Deps {
			bind := filesapp.Binder{Rows: filesdata.Bind, Work: d.Work}
			writer = filesapp.NewWriteEntry(db, bind, blobs, d.Clock, cfg)
			d.Cloud = memorydata.Cloud{
				Lister:  filesapp.NewListSpace(db, bind, cfg),
				Reader:  filesapp.NewReadEntry(db, bind, blobs, cfg),
				Writer:  writer,
				Deleter: filesapp.NewDeleteEntry(db, bind, d.Clock, cfg),
			}
			return d
		})
		for _, k := range filesworker.Kinds(nil) {
			must(t, "register files kind", f.reg.Register(k))
		}
		f.enable(true)

		// Seed a couple of cards before racing writes against Reset.
		cardRaw, err := domain.FormatCard(domain.Card{
			ID: "c-race", Title: "Race", Summary: "Concurrent cloud card.",
			Origin: domain.OriginExplicit, UpdatedAt: f.clock.Now(), Body: "body",
		})
		must(t, "format card", err)
		seedPath, err := filesdomain.ParsePath(domain.CloudRoot + "/" + domain.GlobalCardsPrefix + "seed.md")
		must(t, "parse seed path", err)
		_, err = writer.Do(ctx, filesapp.WriteRequest{
			Actor: filesdomain.Actor{Owner: f.owner}, Path: seedPath, Data: cardRaw, MediaType: "text/markdown",
		})
		must(t, "put seed card", err)

		pol := fgPolicy(t, f)
		var (
			wg    sync.WaitGroup
			errCh = make(chan error, 8)
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range 5 {
				rawPath := domain.CloudRoot + "/" + domain.GlobalCardsPrefix + "race-" + string(rune('a'+i)) + ".md"
				fp, err := filesdomain.ParsePath(rawPath)
				if err != nil {
					errCh <- err
					return
				}
				check := func(txCtx context.Context, tx store.Tx) error {
					return pol.CheckCommit(txCtx, tx, toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: rawPath})
				}
				if _, err := writer.Do(ctx, filesapp.WriteRequest{
					Actor: filesdomain.Actor{Owner: f.owner}, Path: fp, Data: cardRaw, MediaType: "text/markdown", Check: check,
				}); err != nil {
					errCh <- err
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			if err := f.svc.Reset(ctx, f.owner); err != nil {
				errCh <- err
			}
		}()
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("unexpected error in Cloud WriteCommit vs Reset race: %v", err)
		}
		if st := f.state(); st.ResetEpoch != 1 {
			t.Fatalf("post-race reset_epoch = %d, want 1", st.ResetEpoch)
		}
	})
}
