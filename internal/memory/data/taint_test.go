package data_test

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
)

// Fork cursors, taint retraction, and the rule that a tainted branch cannot
// write the memory root: a fork inherits its parent's coverage only up to the
// fork point and only within one reset_epoch, always inherits taint, and
// starts its own sequence at 1; a tainted branch's isolated facts are
// retracted while corroborated ones stay; a tainted or legacy-polluted
// foreground run reads the memory root but never writes it, and a
// maintenance run reaches nothing else.

const taintScope = domain.DefaultScopeID

// taintMemCloud is a file inside the cloud memory root.
const taintMemCloud = ".agents/memories/global/cards/a.md"

func taintV2(t *testing.T, db store.DB, fn func(v2 *memorydata.V2Store) error) {
	t.Helper()
	must(t, "v2 tx", db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		return fn(memorydata.NewV2Store(tx, db.Engine()))
	}))
}

func taintCursor(t *testing.T, db store.DB, o kernel.OwnerID, b kernel.BranchID) (c domain.Cursor, found bool) {
	t.Helper()
	taintV2(t, db, func(v2 *memorydata.V2Store) (err error) {
		c, found, err = v2.GetCursor(o, taintScope, b)
		return err
	})
	return c, found
}

func taintFork(t *testing.T, db store.DB, o kernel.OwnerID, child, parent kernel.BranchID, at kernel.Seq) (c domain.Cursor) {
	t.Helper()
	taintV2(t, db, func(v2 *memorydata.V2Store) (err error) {
		c, err = v2.InitForkCursor(o, taintScope, child, parent, at)
		return err
	})
	return c
}

// taintDue are the branches due by asOf.
func taintDue(t *testing.T, db store.DB, o kernel.OwnerID, asOf time.Time) (out []kernel.BranchID) {
	t.Helper()
	taintV2(t, db, func(v2 *memorydata.V2Store) error {
		cs, err := v2.ListDueCursors(o, taintScope, asOf, true, 100)
		for _, c := range cs {
			out = append(out, c.BranchID)
		}
		return err
	})
	return out
}

func TestTaintForkCursorDualSegment(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		due, far := start.Add(time.Hour), start.Add(48*time.Hour)
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			if _, err := v2.ScheduleBranchDue(o, taintScope, "p", due, "m"); err != nil {
				return err
			}
			_, err := v2.AdvanceCursor(o, taintScope, "p", 8, nil, 0)
			return err
		})

		// Inherited coverage is min(parent progress, fork point); own progress starts at 0.
		for _, tc := range []struct {
			child kernel.BranchID
			at    kernel.Seq
			want  kernel.Seq
		}{{"c-before", 5, 5}, {"c-after", 12, 8}, {"c-at", 8, 8}} {
			c := taintFork(t, db, o, tc.child, "p", tc.at)
			if c.InheritedParentBranch != "p" || c.InheritedUpToSeq != tc.want || c.BranchUpToSeq != 0 || c.Tainted {
				t.Fatalf("fork %s at %d = %+v, want inherited %d and own 0", tc.child, tc.at, c, tc.want)
			}
		}

		// The child's own seqs restart at 1: it is due from 0, and its progress never moves the parent.
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			_, err := v2.ScheduleBranchDue(o, taintScope, "c-before", due, "m")
			return err
		})
		if got := taintDue(t, db, o, far); !slices.Contains(got, "c-before") {
			t.Fatalf("fresh fork is not due: %v", got)
		}
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			_, err := v2.AdvanceCursor(o, taintScope, "c-before", 3, nil, 0)
			return err
		})
		if c, _ := taintCursor(t, db, o, "c-before"); c.BranchUpToSeq != 3 || c.InheritedUpToSeq != 5 {
			t.Fatalf("child after its own seq 1..3 = %+v", c)
		}
		if p, _ := taintCursor(t, db, o, "p"); p.BranchUpToSeq != 8 {
			t.Fatalf("child progress moved the parent: %+v", p)
		}

		// A fork of an untracked branch inherits nothing.
		if c := taintFork(t, db, o, "c-orphan", "ghost", 4); c.InheritedUpToSeq != 0 || c.Tainted || c.InheritedParentBranch != "ghost" {
			t.Fatalf("fork of untracked branch = %+v", c)
		}

		// Taint always propagates, and a tainted fork is never due.
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			_, err := v2.MarkCursorTainted(o, taintScope, "p")
			return err
		})
		if c := taintFork(t, db, o, "c-taint", "p", 3); !c.Tainted || c.InheritedUpToSeq != 3 {
			t.Fatalf("fork of tainted parent = %+v", c)
		}
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			_, err := v2.ScheduleBranchDue(o, taintScope, "c-taint", due, "m")
			return err
		})
		if got := taintDue(t, db, o, far); slices.Contains(got, "c-taint") || slices.Contains(got, "p") {
			t.Fatalf("tainted branches are due: %v", got)
		}

		// Coverage never crosses a reset; taint does.
		var epoch int64
		taintV2(t, db, func(v2 *memorydata.V2Store) (err error) {
			epoch, err = v2.ResetScope(o, taintScope)
			return err
		})
		if _, found := taintCursor(t, db, o, "c-after"); found {
			t.Fatal("a clean cursor survived reset")
		}
		if c := taintFork(t, db, o, "c-reset", "p", 5); !c.Tainted || c.InheritedUpToSeq != 0 || c.ResetEpoch != epoch {
			t.Fatalf("fork after reset = %+v (epoch %d)", c, epoch)
		}
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			if _, err := v2.ScheduleBranchDue(o, taintScope, "q", due, "m"); err != nil {
				return err
			}
			_, err := v2.AdvanceCursor(o, taintScope, "q", 4, nil, epoch)
			return err
		})
		if c := taintFork(t, db, o, "c-q", "q", 6); c.InheritedUpToSeq != 4 || c.Tainted {
			t.Fatalf("fork within the new epoch = %+v", c)
		}
		stale := domain.Cursor{BranchUpToSeq: 9, Tainted: true, ResetEpoch: epoch - 1}
		if c := domain.ForkCursor(&stale, o, "", "x", "p", 5, epoch); c.InheritedUpToSeq != 0 || !c.Tainted || c.BranchUpToSeq != 0 {
			t.Fatalf("fork of a stale-epoch parent = %+v", c)
		}
	})
}

func taintCard(id string, branches ...kernel.BranchID) domain.Card {
	c := domain.Card{ID: id, Title: "Title " + id, Summary: "summary of " + id,
		Origin: domain.OriginBackground, UpdatedAt: start, Body: "body of " + id}
	for i, b := range branches {
		c.Sources = append(c.Sources, domain.CardSource{TreeID: "t1", BranchID: string(b), FromSeq: int64(i + 1), ToSeq: int64(i + 2)})
	}
	return c
}

func taintLinked(f *fx, sec, rel string) bool {
	f.t.Helper()
	sum, ok := f.file(domain.SummaryRelPathOfSection(sec))
	if !ok {
		return false
	}
	_, active := domain.SplitSummary(sum)
	return slices.Contains(active, rel)
}

func taintStats(f *fx, rel string) (found bool) {
	f.t.Helper()
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) (err error) {
		_, found, err = r.V2.GetCardStats(f.owner, taintScope, rel)
		return err
	})
	return found
}

func TestTaintRetractionKeepsOnlyCorroboratedFacts(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		const bad, clean = kernel.BranchID("b-bad"), kernel.BranchID("b-clean")
		g, sec := domain.GlobalCardsPrefix, domain.SectionsPrefix+"proj/"+domain.CardsSubdir+"/"
		only, mixed, secOnly, kept, bare := g+"only.md", g+"mixed.md", sec+"only.md", g+"kept.md", g+"bare.md"
		f.putCard(only, taintCard("c-only", bad, bad))
		f.putCard(mixed, taintCard("c-mixed", bad, clean))
		f.putCard(secOnly, taintCard("c-sec", bad))
		f.putCard(kept, taintCard("c-kept", clean))
		f.putCard(bare, taintCard("c-bare"))
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			for i, rel := range []string{only, mixed, secOnly, kept} {
				if _, err := r.V2.RecordCardRead(f.owner, taintScope, rel, "r-read", string(rune('a'+i)), start); err != nil {
					return err
				}
			}
			return nil
		})
		epoch := f.state().ResetEpoch
		for _, s := range []string{domain.GlobalSectionID, "proj"} {
			must(t, "refresh "+s, f.svc.RefreshSummary(f.ctx(), f.owner, taintScope, s, epoch))
		}
		if !taintLinked(f, domain.GlobalSectionID, only) || !taintLinked(f, "proj", secOnly) {
			t.Fatal("summaries do not route the cards before retraction")
		}
		keptBefore, _ := f.file(kept)
		bareBefore, _ := f.file(bare)

		must(t, "retract", f.svc.RetractBranch(f.ctx(), f.owner, taintScope, bad, epoch))

		for _, rel := range []string{only, secOnly} {
			if _, ok := f.file(rel); ok {
				t.Fatalf("%s is backed only by the tainted branch and survived", rel)
			}
			if taintStats(f, rel) {
				t.Fatalf("%s card stats survived its retraction", rel)
			}
		}
		raw, ok := f.file(mixed)
		if !ok {
			t.Fatal("a card with a clean source was deleted")
		}
		c, err := domain.ParseCard([]byte(raw))
		must(t, "parse mixed", err)
		if len(c.Sources) != 1 || c.Sources[0].BranchID != string(clean) || strings.TrimSpace(c.Body) != "body of c-mixed" {
			t.Fatalf("mixed card after retraction = %+v", c)
		}
		if !taintStats(f, mixed) {
			t.Fatal("a kept card lost its stats")
		}
		if got, _ := f.file(kept); got != keptBefore {
			t.Fatal("a clean card changed")
		}
		if got, _ := f.file(bare); got != bareBefore {
			t.Fatal("a card without sources changed")
		}
		if taintLinked(f, domain.GlobalSectionID, only) || taintLinked(f, "proj", secOnly) {
			t.Fatal("a summary still routes a retracted card")
		}
		if !taintLinked(f, domain.GlobalSectionID, mixed) || !taintLinked(f, domain.GlobalSectionID, kept) {
			t.Fatal("the global summary dropped a kept card")
		}

		// Retracting again changes nothing.
		before := maps.Clone(f.cloud.files)
		must(t, "retract again", f.svc.RetractBranch(f.ctx(), f.owner, taintScope, bad, epoch))
		if !maps.EqualFunc(before, f.cloud.files, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatal("a second retraction changed the memory root")
		}
	})
}

func TestTaintRetractionFencedByResetEpoch(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		g := domain.GlobalCardsPrefix
		f.putCard(g+"mixed.md", taintCard("c-mixed", "b-bad", "b-clean"))
		f.putCard(g+"only.md", taintCard("c-only", "b-bad"))
		before := maps.Clone(f.cloud.files)
		err := f.svc.RetractBranch(f.ctx(), f.owner, taintScope, "b-bad", f.state().ResetEpoch+1)
		if !errors.Is(err, domain.ErrEpochMismatch) {
			t.Fatalf("retract under a stale epoch = %v, want ErrEpochMismatch", err)
		}
		if !maps.EqualFunc(before, f.cloud.files, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatal("a stale-epoch retraction changed the memory root")
		}
	})
}

// taintLocalRoot is the fixture's memory root reported as a host directory.
type taintLocalRoot struct {
	*clouds
	root string
}

func (l taintLocalRoot) LocalRoot() string { return l.root }

func taintExternal() []wire.Node {
	return []wire.Node{
		{Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}},
		{Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "page"}}, Annotations: wire.Annotations{Sources: []wire.SourceID{"web"}}},
	}
}

func taintPolicy(f *fx, kind rundomain.RunKind, b kernel.BranchID, nodes []wire.Node) *toolrt.PathPolicy {
	f.t.Helper()
	entries := make([]wire.PathEntry, len(nodes))
	for i, n := range nodes {
		entries[i] = wire.PathEntry{Entry: n}
	}
	p, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{Owner: f.owner, Branch: b, Run: "r-" + kernel.RunID(b), RunKind: string(kind), Entries: entries})
	must(f.t, "resolve path policy", err)
	return p
}

func taintCheck(t *testing.T, p *toolrt.PathPolicy, space toolrt.PathSpace, op toolrt.PathOp, target string, allowed bool) {
	t.Helper()
	err := p.Check(space, op, target)
	if allowed && err != nil {
		t.Fatalf("op %d on %q (space %d) denied: %v", op, target, space, err)
	}
	if !allowed && !errors.Is(err, toolrt.ErrPathDenied) {
		t.Fatalf("op %d on %q (space %d) = %v, want ErrPathDenied", op, target, space, err)
	}
}

// taintDeniesMemWrite asserts p reads mem and writes elsewhere but never writes mem.
func taintDeniesMemWrite(t *testing.T, p *toolrt.PathPolicy, space toolrt.PathSpace, mem, other string) {
	t.Helper()
	if p == nil {
		t.Fatal("tainted foreground run has no path policy")
	}
	taintCheck(t, p, space, toolrt.PathWrite, mem, false)
	taintCheck(t, p, space, toolrt.PathRead, mem, true)
	taintCheck(t, p, space, toolrt.PathWrite, other, true)
}

func taintMarkCursor(f *fx, b kernel.BranchID) {
	f.t.Helper()
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
		_, err := r.V2.MarkCursorTainted(f.owner, taintScope, b)
		return err
	})
}

// taintLegacy writes b's memory_threads row as the previous release left it.
func taintLegacy(f *fx, b kernel.BranchID, mode string) {
	f.t.Helper()
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
		if err := r.State.LockUser(f.owner); err != nil {
			return err
		}
		first := mode
		if mode == app.ModePolluted {
			first = app.ModeEnabled
		}
		th := app.Thread{Owner: f.owner, Branch: b, Source: "src-" + uniq(), Mode: first}
		if err := r.State.Restore(app.RestoredState{Owner: f.owner, Threads: []app.Thread{th}}); err != nil {
			return err
		}
		if mode == app.ModePolluted {
			return r.State.Pollute(f.owner, b)
		}
		return nil
	})
}

func taintExternalOn(c *domain.Config) { c.DisableOnExternalContext = true }

func TestTaintPathPolicyCloudRoot(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, taintExternalOn)
		cloud, world := toolrt.PathSpaceCloud, toolrt.PathSpaceWorld

		jail := taintPolicy(f, rundomain.KindMemoryMaintenance, "b-maint", nil)
		if jail == nil {
			t.Fatal("maintenance run has no path policy")
		}
		taintCheck(t, jail, cloud, toolrt.PathWrite, taintMemCloud, true)
		taintCheck(t, jail, cloud, toolrt.PathRead, taintMemCloud, true)
		for _, outside := range []string{"notes/x.md", ".agents/memories-other/x.md", ".agents/x.md"} {
			taintCheck(t, jail, cloud, toolrt.PathWrite, outside, false)
			taintCheck(t, jail, cloud, toolrt.PathRead, outside, false)
		}
		taintCheck(t, jail, world, toolrt.PathWrite, "/tmp/x.md", false)
		taintCheck(t, jail, world, toolrt.PathRead, "/tmp/x.md", false)

		if p := taintPolicy(f, rundomain.KindUser, "b-clean", []wire.Node{{Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}}}); p != nil {
			t.Fatalf("clean branch policy = %+v, want none", p)
		}

		taintMarkCursor(f, "b-cursor")
		taintLegacy(f, "b-polluted", app.ModePolluted)
		taintLegacy(f, "b-disabled", app.ModeDisabled)
		for name, p := range map[string]*toolrt.PathPolicy{
			"external sources": taintPolicy(f, rundomain.KindUser, "b-ext", taintExternal()),
			"tainted cursor":   taintPolicy(f, rundomain.KindContinue, "b-cursor", nil),
			"legacy polluted":  taintPolicy(f, rundomain.KindUser, "b-polluted", nil),
			"legacy disabled":  taintPolicy(f, rundomain.KindUser, "b-disabled", nil),
		} {
			t.Run(name, func(t *testing.T) {
				taintDeniesMemWrite(t, p, cloud, taintMemCloud, "notes/x.md")
				taintCheck(t, p, world, toolrt.PathWrite, "/tmp/x.md", true)
			})
		}
	})
}

func TestTaintPathPolicyLocalRoot(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), ".agents", "memories")
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Cloud = taintLocalRoot{clouds: d.Cloud.(*clouds), root: root}
			return d
		}, taintExternalOn)
		world := toolrt.PathSpaceWorld
		mem := filepath.Join(root, "global", "cards", "a.md")
		other := filepath.Join(filepath.Dir(root), "notes.md")

		jail := taintPolicy(f, rundomain.KindMemoryMaintenance, "b-maint", nil)
		if jail == nil {
			t.Fatal("maintenance run has no path policy")
		}
		taintCheck(t, jail, world, toolrt.PathWrite, mem, true)
		taintCheck(t, jail, world, toolrt.PathRead, mem, true)
		for _, outside := range []string{other, root + "-other/a.md", "/tmp/x.md"} {
			taintCheck(t, jail, world, toolrt.PathWrite, outside, false)
			taintCheck(t, jail, world, toolrt.PathRead, outside, false)
		}

		if p := taintPolicy(f, rundomain.KindUser, "b-clean", nil); p != nil {
			t.Fatalf("clean branch policy = %+v, want none", p)
		}
		taintMarkCursor(f, "b-cursor")
		taintDeniesMemWrite(t, taintPolicy(f, rundomain.KindUser, "b-cursor", nil), world, mem, other)
		taintDeniesMemWrite(t, taintPolicy(f, rundomain.KindUser, "b-ext", taintExternal()), world, mem, other)
	})
}

func taintRunEnded(f *fx, b kernel.BranchID) {
	f.t.Helper()
	must(f.t, "run ended", f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
		return f.svc.OnRunEnded(ctx, tx, rundomain.RunEnded{Run: kernel.RunID("r-" + uniq()), Owner: f.owner, Branch: b,
			Kind: rundomain.KindUser, Model: "m", Succeeded: true})
	}))
}

func TestTaintLegacyPollutedBranchStaysFrozen(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		far := start.Add(30 * 24 * time.Hour)
		taintLegacy(f, "b-pol", app.ModePolluted)
		taintLegacy(f, "b-dis", app.ModeDisabled)
		taintLegacy(f, "b-ok", app.ModeEnabled)

		// Before any v2 cursor exists, the legacy mode alone denies writes.
		taintDeniesMemWrite(t, taintPolicy(f, rundomain.KindUser, "b-pol", nil), toolrt.PathSpaceCloud, taintMemCloud, "notes/x.md")
		if p := taintPolicy(f, rundomain.KindUser, "b-ok", nil); p != nil {
			t.Fatalf("legacy enabled branch policy = %+v, want none", p)
		}

		// Runs on legacy-tainted branches start tainted cursors that never come due, run after run.
		for range 2 {
			for _, b := range []kernel.BranchID{"b-pol", "b-dis", "b-ok"} {
				taintRunEnded(f, b)
			}
		}
		for _, b := range []kernel.BranchID{"b-pol", "b-dis"} {
			if c, found := taintCursor(t, db, f.owner, b); !found || !c.Tainted || c.DueAt != nil {
				t.Fatalf("legacy-tainted %s cursor = %+v (found %v)", b, c, found)
			}
		}
		if c, _ := taintCursor(t, db, f.owner, "b-ok"); c.Tainted || c.DueAt == nil {
			t.Fatalf("clean branch cursor = %+v", c)
		}
		if got := taintDue(t, db, f.owner, far); !slices.Equal(got, []kernel.BranchID{"b-ok"}) {
			t.Fatalf("due branches = %v, want only b-ok", got)
		}

		// A branch tainted after extraction keeps its progress (so its facts can be
		// retracted) but leaves the due list for good.
		taintV2(t, db, func(v2 *memorydata.V2Store) error {
			if _, err := v2.AdvanceCursor(f.owner, taintScope, "b-ok", 6, &far, 0); err != nil {
				return err
			}
			if _, err := v2.MarkCursorTainted(f.owner, taintScope, "b-ok"); err != nil {
				return err
			}
			_, err := v2.ScheduleBranchDue(f.owner, taintScope, "b-ok", start, "m")
			return err
		})
		if c, _ := taintCursor(t, db, f.owner, "b-ok"); !c.Tainted || c.DueAt != nil || c.BranchUpToSeq != 6 {
			t.Fatalf("branch tainted after extraction = %+v", c)
		}
		if got := taintDue(t, db, f.owner, far); len(got) != 0 {
			t.Fatalf("due branches after taint = %v, want none", got)
		}

		// Migration carries a legacy taint to a branch that never ran under the new release.
		taintLegacy(f, "b-idle", app.ModePolluted)
		must(t, "migrate legacy", f.svc.MigrateLegacy(f.ctx(), f.owner, taintScope, f.state().ResetEpoch))
		if c, found := taintCursor(t, db, f.owner, "b-idle"); !found || !c.Tainted || c.DueAt != nil {
			t.Fatalf("migrated legacy-polluted cursor = %+v (found %v)", c, found)
		}
	})
}
