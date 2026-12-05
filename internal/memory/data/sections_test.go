package data_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdata "github.com/mochyai/mochy/internal/work/data"
)

// seedSections writes a global summary and four sections: two with a
// summary, one with a card only, and one under a reserved name.
func seedSections(f *fx) {
	f.putFile(domain.GlobalSummaryRelPath, []byte("- global fact\n"))
	f.putFile("sections/work/summary.md", []byte("# Work notes\n- work fact\n"))
	f.putFile("sections/home/summary.md", []byte("Home notes\n- home fact\n"))
	f.putCard("sections/cards-only/cards/c.md", domain.Card{ID: "c-c", Title: "C", Summary: "c", Origin: "explicit"})
	f.putFile("sections/_reserved/summary.md", []byte("- reserved fact\n"))
}

// The sections are listed by name, each with its summary's first line;
// a name with a leading underscore is no section.
func TestSectionsListedByName(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		seedSections(f)
		got, err := f.svc.Sections(f.ctx(), f.owner)
		must(t, "sections", err)
		var names []string
		for _, s := range got {
			names = append(names, s.Name)
		}
		if !slices.Equal(names, []string{"cards-only", "home", "work"}) {
			t.Fatalf("sections = %v", names)
		}
		if got[0].Summary != "" || got[1].Description != "Home notes" || got[2].Description != "Work notes" ||
			!strings.Contains(got[2].Summary, "- work fact") {
			t.Fatalf("sections = %+v", got)
		}
	})
}

// The agent's sections that exist load their summaries; the others are
// ignored. A loaded section leaves the list, one without a summary stays.
func TestEpochLoadsTheAgentsSections(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		seedSections(f)
		epoch := func(sections ...string) string {
			t.Helper()
			frags, err := f.svc.ContributeEpoch(f.ctx(), inject.EpochReq{Owner: f.owner, MemorySections: sections})
			must(t, "contribute epoch", err)
			if len(frags) != 1 {
				t.Fatalf("fragments = %q", frags)
			}
			return frags[0]
		}
		plain := epoch()
		if strings.Contains(plain, "### Section:") || strings.Contains(plain, "_reserved") {
			t.Fatalf("epoch without sections =\n%s", plain)
		}
		for _, n := range []string{"cards-only", "home", "work"} {
			if !strings.Contains(plain, "sections/"+n+"/summary.md") {
				t.Fatalf("section %s not listed:\n%s", n, plain)
			}
		}
		pinned := epoch("work", "gone", "cards-only", "_reserved")
		if !strings.Contains(pinned, "### Section: work\n# Work notes\n- work fact") {
			t.Fatalf("work summary not loaded:\n%s", pinned)
		}
		if strings.Contains(pinned, "sections/work/summary.md") {
			t.Fatalf("loaded section still listed:\n%s", pinned)
		}
		if strings.Contains(pinned, "### Section: cards-only") || !strings.Contains(pinned, "sections/cards-only/summary.md") {
			t.Fatalf("section without a summary loaded or unlisted:\n%s", pinned)
		}
		if strings.Contains(pinned, "gone") || strings.Contains(pinned, "reserved") {
			t.Fatalf("missing or reserved section shown:\n%s", pinned)
		}
		if !strings.Contains(pinned, "sections/home/summary.md") {
			t.Fatalf("unpinned section unlisted:\n%s", pinned)
		}
	})
}

// The epoch tells an agent that can write files where its memory lives,
// and one that cannot that memory is read-only; the default is writable,
// so an epoch from before the tier was kept reads as it did.
func TestEpochGuideFollowsTheReadOnlyTier(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		seedSections(f)
		for _, tc := range []struct {
			readOnly bool
			want     string
		}{
			{false, "Memory root:"},
			{true, "read-only in this mode"},
		} {
			frags, err := f.svc.ContributeEpoch(f.ctx(), inject.EpochReq{Owner: f.owner, HasCloudSpace: true, MemoryReadOnly: tc.readOnly})
			must(t, "contribute epoch", err)
			if len(frags) != 1 || !strings.Contains(frags[0], tc.want) {
				t.Fatalf("read-only %v: epoch = %q, want %q", tc.readOnly, frags, tc.want)
			}
		}
	})
}

// countingVectors counts the searches a pre-recall makes.
type countingVectors struct {
	domain.NoopVectorIndex
	searches int
}

func (v *countingVectors) Search(context.Context, domain.VectorQuery) ([]domain.VectorHit, error) {
	v.searches++
	return nil, nil
}

// A chat run gets no pre-recall, and is learned from as an agent run is.
func TestChatRunHasNoPreRecallAndIsLearned(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		vec := &countingVectors{}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Vectors = vec
			return d
		}, func(cfg *domain.Config) { cfg.VectorPreRecall = true })
		f.enable(true)
		entries := []wire.PathEntry{{Entry: wire.Node{ID: "u1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "what do I prefer"}}}}}
		req := inject.Req{Owner: f.owner, Mode: wire.ModeChat, Entries: entries}
		nodes, err := f.svc.Contribute(f.ctx(), req)
		if err != nil || nodes != nil || vec.searches != 0 {
			t.Fatalf("chat pre-recall = %v, %v after %d searches", nodes, err, vec.searches)
		}
		req.Mode = wire.ModeAgent
		if _, err := f.svc.Contribute(f.ctx(), req); err != nil || vec.searches != 1 {
			t.Fatalf("agent pre-recall = %v after %d searches", err, vec.searches)
		}

		b := kernel.BranchID("b-chat-" + uniq())
		must(t, "end", f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
			return f.svc.OnRunEnded(ctx, tx, rundomain.RunEnded{Run: kernel.RunID("r-" + uniq()), Owner: f.owner, Branch: b,
				Kind: rundomain.KindUser, Model: "m", Succeeded: true})
		}))
		if len(f.live(app.KindMaintain)) != 1 {
			t.Fatalf("chat run not queued for learning")
		}
	})
}

// A card under a reserved name is no global card: refreshing the summaries
// leaves it out of the global summary and writes no summary for the name.
func TestReservedSectionCardsStayOutOfTheGlobalSummary(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{memorydata.Migrations(), workdata.Migrations()}, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "own")
		editPutCards(f, editSectionCardsPrefix("_global"), "stray")
		must(t, "refresh", f.svc.RefreshSummaries(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch))
		global, ok := f.file(domain.GlobalSummaryRelPath)
		if !ok || !strings.Contains(global, "Title c-own") || strings.Contains(global, "Title c-stray") {
			t.Fatalf("global summary =\n%s", global)
		}
		if _, ok := f.file("sections/_global/summary.md"); ok {
			t.Fatalf("summary written for a reserved name")
		}
	})
}
