package data_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	machineexec "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modelsql "github.com/mochyai/mochy/internal/model/data/sql"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func listStatsMap(t *testing.T, f *fx) map[string]domain.CardStats {
	t.Helper()
	out := map[string]domain.CardStats{}
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
		rows, err := r.V2.ListCardStats(f.owner, domain.DefaultScopeID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			out[row.RelPath] = row
		}
		return nil
	})
	return out
}

func fgPolicy(t *testing.T, f *fx) *toolrt.PathPolicy {
	t.Helper()
	pol, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{Owner: f.owner, Run: "r-fg"})
	must(t, "ResolvePathPolicy fg", err)
	return pol
}

// BeginRead captures reset_epoch before reading and re-verifies it under
// LockScope when finish runs. A late old read that started before Reset must
// leave zero dirty or orphan rows in all three post-Reset states:
//  1. New card exists and is unread -> 0 stats rows;
//  2. New card exists and was already read with an earlier timestamp -> post-Reset timestamp preserved;
//  3. Card has not been recreated yet -> 0 orphan rows.
func TestBeginReadResetEpochFenceThreeCases(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		pol := fgPolicy(t, f)

		const (
			pUnread  = domain.GlobalCardsPrefix + "unread.md"
			pRead    = domain.GlobalCardsPrefix + "already-read.md"
			pMissing = domain.GlobalCardsPrefix + "not-rebuilt.md"
		)
		tStart := f.clock.Now()
		// Start three reads at epoch 0 (with a later timestamp on pRead to
		// prove the epoch fence — not just timestamp monotonicity — blocks it).
		finUnread := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + pUnread, StartedAt: tStart.Add(10 * time.Minute),
		})
		finRead := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + pRead, StartedAt: tStart.Add(10 * time.Minute),
		})
		finMissing := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + pMissing, StartedAt: tStart.Add(10 * time.Minute),
		})
		if finUnread == nil || finRead == nil || finMissing == nil {
			t.Fatalf("expected non-nil BeginRead finish callbacks: %v %v %v", finUnread != nil, finRead != nil, finMissing != nil)
		}

		// Reset bumps reset_epoch from 0 -> 1 and wipes memory_card_stats.
		must(t, "reset", f.svc.Reset(f.ctx(), f.owner))

		// Case 1 vs Case 3 distinction: recreate real post-Reset card files for
		// pUnread (never read after Reset) and pRead (read after Reset), while
		// leaving pMissing absent from storage.
		rebuiltRaw, err := domain.FormatCard(domain.Card{
			ID: "c-rebuilt-unread", Title: "Rebuilt Unread", Summary: "New card after reset.",
			Origin: domain.OriginExplicit, UpdatedAt: tStart, Body: "fresh body",
		})
		must(t, "format rebuilt unread", err)
		must(t, "write rebuilt unread", f.clouds.Write(f.ctx(), f.owner, pUnread, rebuiltRaw, ""))
		rebuiltReadRaw, err := domain.FormatCard(domain.Card{
			ID: "c-rebuilt-read", Title: "Rebuilt Read", Summary: "New read card after reset.",
			Origin: domain.OriginExplicit, UpdatedAt: tStart, Body: "fresh read body",
		})
		must(t, "format rebuilt read", err)
		must(t, "write rebuilt read", f.clouds.Write(f.ctx(), f.owner, pRead, rebuiltReadRaw, ""))

		// Case 2: Post-Reset read of pRead at tStart+1m (earlier than stale read's tStart+10m).
		tNewRead := tStart.Add(time.Minute)
		finPost := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + pRead, StartedAt: tNewRead,
		})
		if finPost == nil {
			t.Fatal("expected non-nil post-Reset BeginRead callback")
		}
		finPost(f.ctx(), tStart)

		// Now all three stale pre-Reset reads finish.
		finUnread(f.ctx(), tStart)
		finRead(f.ctx(), tStart)
		finMissing(f.ctx(), tStart)

		got := listStatsMap(t, f)
		if _, exists := got[pUnread]; exists {
			t.Fatalf("Case 1 violated: stale read inserted stats for unread post-Reset card: %+v", got[pUnread])
		}
		if st, ok := got[pRead]; !ok || st.LastUsedAt == nil || !st.LastUsedAt.Equal(tNewRead) {
			t.Fatalf("Case 2 violated: post-Reset pRead stats = (%+v, ok=%v), want LastUsedAt=%v", st, ok, tNewRead)
		}
		if _, exists := got[pMissing]; exists {
			t.Fatalf("Case 3 violated: stale read inserted orphan stats row: %+v", got[pMissing])
		}
	})
}

// Non-card reads and Desktop remote machine / container world paths execute
// zero DB queries in ResolvePathPolicy and BeginRead, write zero card stats,
// and enqueue zero refreshes.
func TestBeginReadZeroSQLAndDesktopWorldIsolation(t *testing.T) {
	t.Parallel()
	var m storetest.Meter
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)

		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)
		localPrefix := machineexec.LocalWorldKeyPrefix(f.owner, "local-mach")
		f.svc.SetLocalWorldPrefix(localPrefix)

		watched := m.Watch(f.ctx())
		before := m.Counts()

		// 1. ResolvePathPolicy executes 0 DB queries.
		pol, err := f.svc.ResolvePathPolicy(watched, toolrt.PathPolicyReq{Owner: f.owner, Run: "r-fg"})
		must(t, "ResolvePathPolicy", err)

		// 2. Non-card reads (summary, reserved underscore sections, uppercase .MD,
		// unrelated paths) execute 0 DB queries.
		for _, ev := range []toolrt.ReadEvent{
			{Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: filepath.Join(root, "global", "summary.md"), StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: filepath.Join(root, "sections", "_private", "cards", "a.md"), StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: filepath.Join(root, "global", "cards", "UPPER.MD"), StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: "/home/u/project/main.go", StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceCloud, Target: "notes/readme.md", StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + domain.GlobalSummaryRelPath, StartedAt: f.clock.Now()},
			{Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/sections/_private/cards/a.md", StartedAt: f.clock.Now()},
		} {
			if fin := pol.BeginRead(watched, ev); fin != nil {
				t.Fatalf("non-card read %+v unexpectedly returned finish callback", ev)
			}
		}

		// 3. Remote machine & container WorldKeys targeting the exact same path
		// execute 0 DB queries and enqueue 0 refreshes.
		cardAbs := filepath.Join(root, "global", "cards", "a.md")
		for _, remoteKey := range []string{
			machineexec.LocalWorldKeyPrefix(f.owner, "remote-mach") + "k/1",
			"docker:container-42",
			"",
		} {
			if fin := pol.BeginRead(watched, toolrt.ReadEvent{
				Space: toolrt.PathSpaceWorld, WorldKey: remoteKey, Target: cardAbs, StartedAt: f.clock.Now(),
			}); fin != nil {
				t.Fatalf("remote WorldKey %q unexpectedly returned BeginRead finish", remoteKey)
			}
			must(t, "remote WriteCommit", pol.Commit(watched, nil, toolrt.WriteCommit{
				Space: toolrt.PathSpaceWorld, WorldKey: remoteKey, Target: cardAbs,
			}, func() error { return nil }))
		}

		cost := m.Counts().Sub(before)
		if cost.Txs != 0 || cost.Statements != 0 {
			t.Fatalf("non-card / remote-world reads+commits cost = %+v, want 0 Txs and 0 Statements", cost)
		}
		if len(listStatsMap(t, f)) != 0 || len(f.live(app.KindRefresh)) != 0 {
			t.Fatalf("unexpected stats=%d or refreshes=%d for remote world", len(listStatsMap(t, f)), len(f.live(app.KindRefresh)))
		}

		// 4. Local machine WorldKey matching localPrefix records last_used_at and enqueues refresh.
		tUsed := f.clock.Now().Add(time.Minute)
		finLocal := pol.BeginRead(watched, toolrt.ReadEvent{
			Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: cardAbs, StartedAt: tUsed,
		})
		if finLocal == nil {
			t.Fatal("local machine WorldKey returned nil BeginRead finish")
		}
		finLocal(watched, f.clock.Now())
		got := listStatsMap(t, f)
		if st, ok := got[domain.GlobalCardsPrefix+"a.md"]; !ok || st.LastUsedAt == nil || !st.LastUsedAt.Equal(tUsed) {
			t.Fatalf("local BeginRead stats = (%+v, ok=%v), want LastUsedAt=%v", st, ok, tUsed)
		}
		must(t, "local WriteCommit", pol.Commit(watched, nil, toolrt.WriteCommit{
			Space: toolrt.PathSpaceWorld, WorldKey: localPrefix + "k/1", Target: cardAbs,
		}, func() error { return nil }))
		if len(f.live(app.KindRefresh)) != 1 {
			t.Fatalf("local WriteCommit refresh items = %d, want 1", len(f.live(app.KindRefresh)))
		}
	}, matrix.Wrap(m.Wrap))
}

// Foreground WriteCommit enqueues KindRefresh for both global/cards/*.md and
// sections/*/cards/*.md while ignoring non-card paths, and hidden/maintenance
// runs attach no BeginRead hook and never write memory_card_stats.
func TestWriteCommitGlobalAndSectionCardsAndHiddenNoStats(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)

		// Hidden and maintenance runs never attach BeginRead.
		for _, req := range []toolrt.PathPolicyReq{
			{Owner: f.owner, Run: "r-hidden", Hidden: true},
			{Owner: f.owner, Run: "r-maint", Hidden: true, SourceKind: string(agentdomain.RefBuiltin), SourceID: rundomain.MaintenancePresetID},
		} {
			pol, err := f.svc.ResolvePathPolicy(f.ctx(), req)
			must(t, "ResolvePathPolicy hidden", err)
			if pol.BeginRead != nil {
				t.Fatalf("hidden/maintenance policy %+v unexpectedly attached BeginRead", req)
			}
		}

		// Foreground Cloud WriteCommit fires inside Tx for global & section cards, not non-cards.
		pol := fgPolicy(t, f)
		f.inTx(func(ctx context.Context, tx store.Tx, _ app.Repos) error {
			return pol.Commit(ctx, tx, toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: "notes/other.md"}, nil)
		})
		if len(f.live(app.KindRefresh)) != 0 {
			t.Fatalf("non-card WriteCommit enqueued refresh")
		}

		for _, target := range []string{
			domain.CloudRoot + "/" + domain.GlobalCardsPrefix + "g1.md",
			domain.CloudRoot + "/sections/work/cards/s1.md",
		} {
			f.inTx(func(ctx context.Context, tx store.Tx, _ app.Repos) error {
				return pol.Commit(ctx, tx, toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: target}, nil)
			})
			if len(f.live(app.KindRefresh)) != 1 {
				t.Fatalf("WriteCommit(%q) refresh items = %d, want 1", target, len(f.live(app.KindRefresh)))
			}
			// Drain refresh before testing next path.
			out, ran := f.run(app.KindRefresh)
			if !ran || out.Kind != workdomain.OutcomeSucceeded {
				t.Fatalf("Refresh after %q = (%+v, ran=%v)", target, out, ran)
			}
		}
	})
}

// A cold card evicted from the 24-slot frontpage returns to summary.md on the
// next Refresh after a Read at t+30m, and a subsequent Read 5m later advances
// last_used_at immediately (confirming the retired 1h cooldown is gone).
func TestCardEvictionAndRecallAt30MinWithoutCooldown(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		t0 := f.clock.Now()

		// Seed 24 recent cards + 1 older cold card.
		for i := range 24 {
			name := fmt.Sprintf("hot-%02d.md", i)
			raw, err := domain.FormatCard(domain.Card{
				ID: fmt.Sprintf("c-hot-%02d", i), Title: fmt.Sprintf("Hot %02d", i),
				Summary: "Hot card.", Origin: domain.OriginBackground, UpdatedAt: t0, Body: "body",
			})
			must(t, "format hot", err)
			must(t, "write hot", f.clouds.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+name, raw, ""))
		}
		coldRel := domain.GlobalCardsPrefix + "cold.md"
		coldRaw, err := domain.FormatCard(domain.Card{
			ID: "c-cold", Title: "Cold Topic", Summary: "Cold card recalled by read.",
			Origin: domain.OriginBackground, UpdatedAt: t0.Add(-24 * time.Hour), Body: "cold body",
		})
		must(t, "format cold", err)
		must(t, "write cold", f.clouds.Write(f.ctx(), f.owner, coldRel, coldRaw, ""))

		refreshAll(f)
		sum1, _ := f.file(domain.GlobalSummaryRelPath)
		if strings.Contains(sum1, coldRel) {
			t.Fatalf("cold card unexpectedly on initial 24-card frontpage:\n%s", sum1)
		}

		// Read cold card at t0+30m -> last_used_at updates -> Refresh brings it onto frontpage.
		pol := fgPolicy(t, f)
		t30 := t0.Add(30 * time.Minute)
		f.clock.AdvanceTo(t30)
		fin := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + coldRel, StartedAt: t30,
		})
		fin(f.ctx(), t0.Add(-24*time.Hour))
		if st := listStatsMap(t, f)[coldRel]; st.LastUsedAt == nil || !st.LastUsedAt.Equal(t30) {
			t.Fatalf("cold card stats at t+30m = %+v, want LastUsedAt=%v", st, t30)
		}
		refreshAll(f)
		sum2, _ := f.file(domain.GlobalSummaryRelPath)
		if !strings.Contains(sum2, coldRel) {
			t.Fatalf("cold card missing from frontpage after t+30m read + Refresh:\n%s", sum2)
		}

		// Second read 5m later (within retired 1h cooldown) still advances last_used_at.
		t35 := t0.Add(35 * time.Minute)
		f.clock.AdvanceTo(t35)
		fin2 := pol.BeginRead(f.ctx(), toolrt.ReadEvent{
			Space: toolrt.PathSpaceCloud, Target: domain.CloudRoot + "/" + coldRel, StartedAt: t35,
		})
		fin2(f.ctx(), t0.Add(-24*time.Hour))
		if st := listStatsMap(t, f)[coldRel]; st.LastUsedAt == nil || !st.LastUsedAt.Equal(t35) {
			t.Fatalf("cold card stats at t+35m = %+v, want LastUsedAt=%v (no 1h cooldown)", st, t35)
		}
	})
}

// On Desktop (LocalRoot != ""), if a foreground card write lands on disk and
// crashes before enqueueing KindRefresh, Maintain detects the stale existing
// summary baseline and enqueues KindRefresh to heal it.
func TestDesktopSelfHealStaleLocalSummaryInMaintain(t *testing.T) {
	t.Parallel()
	matrix.One(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)

		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = local
			return d
		})
		f.enable(true)

		// Publish initial summary containing card A.
		cardA, err := domain.FormatCard(domain.Card{
			ID: "c-a", Title: "Card A", Summary: "First card.", Origin: domain.OriginExplicit, UpdatedAt: f.clock.Now(), Body: "A",
		})
		must(t, "format A", err)
		must(t, "write A", local.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"a.md", cardA, ""))
		must(t, "refresh initial", f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, 0))

		// Simulate crash between Local publish and KindRefresh enqueue: write card B
		// directly on disk without enqueueing any work item.
		cardB, err := domain.FormatCard(domain.Card{
			ID: "c-b", Title: "Card B", Summary: "Second card written before crash.", Origin: domain.OriginExplicit, UpdatedAt: f.clock.Now().Add(time.Minute), Body: "B",
		})
		must(t, "format B", err)
		must(t, "write B directly", os.WriteFile(filepath.Join(root, "global", "cards", "b.md"), cardB, 0o600))
		if len(f.live(app.KindRefresh)) != 0 {
			t.Fatalf("unexpected pre-existing refresh items")
		}

		payload, err := json.Marshal(app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0})
		must(t, "marshal maintain", err)
		if out := f.svc.Maintain(f.ctx(), workapp.AttemptInput{Payload: payload}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("Maintain = %+v", out)
		}
		if len(f.live(app.KindRefresh)) != 1 {
			t.Fatalf("expected Maintain self-heal to enqueue KindRefresh, got %d", len(f.live(app.KindRefresh)))
		}
		out, ran := f.run(app.KindRefresh)
		if !ran || out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("self-heal Refresh = (%+v, ran=%v)", out, ran)
		}
		rawSum, _, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read healed summary", err)
		if !strings.Contains(string(rawSum), "global/cards/b.md") {
			t.Fatalf("healed summary missing card B:\n%s", string(rawSum))
		}
	})
}

// Readiness ignores legacy memory_consolidation_progress.max_thread_count once
// reset_epoch > 0, preventing stale pre-reset counts from resurrecting on rollback.
func TestReadinessIgnoresLegacyCountAfterReset(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		must(t, "write summary", f.clouds.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte("## Active Cards\n- [A](global/cards/a.md) — a\n"), ""))
		must(t, "write card", f.clouds.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"a.md", []byte("---\nid: c-a\ntitle: A\nsummary: a\n---\nbody\n"), ""))
		seedLegacy := func() {
			must(t, "seed legacy progress", db.InTx(f.ctx(), func(_ context.Context, tx store.Tx) error {
				_, err := query.Of(tx).Exec(
					`INSERT INTO memory_consolidation_progress (owner, max_thread_count) VALUES (?, 42)
					 ON CONFLICT (owner) DO UPDATE SET max_thread_count = 42`,
					string(f.owner),
				)
				return err
			}))
		}
		seedLegacy()

		// At reset_epoch == 0, legacy count still applies.
		r0, err := f.svc.Readiness(f.ctx(), f.owner, 20)
		must(t, "Readiness epoch 0", err)
		if r0.MaxThreadCount != 42 || !r0.Ready {
			t.Fatalf("epoch 0 readiness = %+v, want MaxThreadCount=42 Ready=true", r0)
		}

		// After Reset (reset_epoch == 1), even if a stale legacy row exists (e.g.
		// after rolling back from a release that stops clearing legacy tables),
		// Readiness counts only live cards.
		must(t, "reset", f.svc.Reset(f.ctx(), f.owner))
		seedLegacy()
		must(t, "rewrite summary", f.clouds.Write(f.ctx(), f.owner, domain.GlobalSummaryRelPath, []byte("## Active Cards\n- [A](global/cards/a.md) — a\n"), ""))
		must(t, "rewrite card", f.clouds.Write(f.ctx(), f.owner, domain.GlobalCardsPrefix+"a.md", []byte("---\nid: c-a\ntitle: A\nsummary: a\n---\nbody\n"), ""))

		r1, err := f.svc.Readiness(f.ctx(), f.owner, 20)
		must(t, "Readiness epoch 1", err)
		if r1.MaxThreadCount != 1 || r1.Ready {
			t.Fatalf("epoch 1 readiness = %+v, want MaxThreadCount=1 Ready=false", r1)
		}
	})
}

// Fixed-window debounce keeps the first pending due_at across repeated
// foreground turns, and DefaultModel resolves deployment memory default ->
// owner default agent model cleanly.
func TestFixedWindowDebounceAndModelFallbackChain(t *testing.T) {
	t.Parallel()
	migs := []store.Migrations{memorydata.Migrations(), workdata.Migrations(), modelsql.Migrations()}
	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
		cat := modelsql.NewCatalog(db)
		chans := modelsql.NewChannels(db)
		routes := modelsql.NewRoutes(db)
		settingsRepo := modelsql.NewSettings(db)
		dep := modelapp.NewDeployment("agent-default", []modelapp.DefaultModel{
			{ID: "agent-default", Name: "Agent Default", ContextWindow: 64000, Caps: modeldomain.Capabilities{Modalities: modeldomain.Modalities{In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityText}}}},
			{ID: "mem-default", Name: "Mem Default", ContextWindow: 64000, Caps: modeldomain.Capabilities{Modalities: modeldomain.Modalities{In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityText}}}},
		}, nil, nil)
		defaults := modelapp.NewDefaults(dep.Defaults, settingsRepo)
		models := modelapp.NewCatalog(cat, chans, routes, modelapp.WithDefaults(defaults))

		// 1. Without deployment memory default, DefaultModel falls back to owner's
		// default agent model ("agent-default").
		f1 := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Models = models
			d.ModelDefaults = defaults
			return d
		})
		f1.enable(true)
		gotDefault, err := f1.svc.DefaultModel(f1.ctx(), f1.owner)
		must(t, "DefaultModel agent fallback", err)
		if gotDefault != "agent-default" {
			t.Fatalf("DefaultModel = %q, want %q", gotDefault, "agent-default")
		}

		// 2. With deployment memory default configured, it wins over agent default.
		f2 := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Models = models
			d.ModelDefaults = defaults
			return d
		}, func(c *domain.Config) {
			c.ConsolidationModel = "mem-default"
		})
		gotMem, err := f2.svc.DefaultModel(f2.ctx(), f2.owner)
		must(t, "DefaultModel memory default", err)
		if gotMem != "mem-default" {
			t.Fatalf("DefaultModel = %q, want %q", gotMem, "mem-default")
		}

		// 3. Repeated foreground OnRunEnded calls keep the first fixed-window due_at.
		br := kernel.BranchID("b-deb-" + uniq())
		t0 := f1.clock.Now()
		fenceForeground(f1, br)
		wantDue := t0.Add(domain.IdleDelay)
		c1, ok := fenceCursor(f1, br)
		if !ok || c1.DueAt == nil || !c1.DueAt.Equal(wantDue) {
			t.Fatalf("first turn cursor = (%+v, ok=%v), want DueAt=%v", c1, ok, wantDue)
		}
		f1.advance(5 * time.Minute)
		fenceForeground(f1, br)
		c2, ok := fenceCursor(f1, br)
		if !ok || c2.DueAt == nil || !c2.DueAt.Equal(wantDue) {
			t.Fatalf("second turn moved fixed-window due_at to %v, want %v", c2.DueAt, wantDue)
		}
	})
}

// Restore clears memory_card_stats ONLY for the paths actually imported while
// preserving unrelated user card stats and enqueueing KindRefresh.
func TestRestoreClearsOnlyImportedCardStats(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)

		keepRel := domain.GlobalCardsPrefix + "keep.md"
		impRel := domain.GlobalCardsPrefix + "imported.md"
		tKeep := f.clock.Now().Add(time.Minute)
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			if err := r.V2.TouchCardUsed(f.owner, domain.DefaultScopeID, keepRel, tKeep, f.clock.Now()); err != nil {
				return err
			}
			return r.V2.TouchCardUsed(f.owner, domain.DefaultScopeID, impRel, tKeep, f.clock.Now())
		})

		restore := app.NewRestore(f.db, memorydata.Binder(f.db), f.clouds).WithWork(f.queue, f.clock)
		must(t, "Restore.Do", restore.Do(f.ctx(), app.RestoredState{
			Owner: f.owner,
			Files: map[string][]byte{
				impRel: []byte("---\nid: c-imp\ntitle: Imported\nsummary: Imported card.\n---\nbody\n"),
			},
		}))
		stats := listStatsMap(t, f)
		if st, ok := stats[keepRel]; !ok || st.LastUsedAt == nil || !st.LastUsedAt.Equal(tKeep) {
			t.Fatalf("unrelated user card stats altered by Restore: %+v ok=%v", st, ok)
		}
		if _, exists := stats[impRel]; exists {
			t.Fatalf("imported card stats not cleared by Restore: %+v", stats[impRel])
		}
		if len(f.live(app.KindRefresh)) != 1 {
			t.Fatalf("Restore did not enqueue KindRefresh: got %d", len(f.live(app.KindRefresh)))
		}
	})
}
