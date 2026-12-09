package data_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// SelectActiveCards clamps future card timestamps to <= now so a card with a
// hallucinated future updated_at never gains decay immunity or outranks a
// genuinely fresh card.
func TestSelectActiveCardsClampsFutureTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-1 * time.Hour)
	future := now.Add(365 * 24 * time.Hour)

	cards := []domain.CardEntry{
		{
			RelPath: "global/cards/future-old.md",
			Card:    domain.Card{ID: "c-future", Title: "Future Old", Summary: "hallucinated future date", UpdatedAt: future},
		},
		{
			RelPath: "global/cards/real-recent.md",
			Card:    domain.Card{ID: "c-recent", Title: "Real Recent", Summary: "actually updated an hour ago", UpdatedAt: recent},
		},
	}
	stats := map[string]domain.CardStats{
		"global/cards/future-old.md":  {ReadCount: 0, CitedCount: 0, CreatedAt: old},
		"global/cards/real-recent.md": {ReadCount: 0, CitedCount: 0, CreatedAt: recent},
	}

	got := domain.SelectActiveCards(cards, stats, now, 1)
	if len(got) != 1 || got[0].RelPath != "global/cards/real-recent.md" {
		t.Fatalf("SelectActiveCards(max=1) = %+v, want real-recent.md over future-dated old card", got)
	}
}

// Declarative DenyWrite blocks agent writes to global/summary.md,
// _global/summary.md, sections/*/summary.md (including newly invented sections
// and case variants) across both maintenance and foreground runs and across
// both Cloud and Desktop (Local) deployment forms, while keeping reads and
// card writes open and ParseCard lenient on historical non-numeric source seqs.
func TestSummaryDenyWriteAndLenientCardRead(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		// 1. Cloud deployment form (maintenance & foreground).
		f := newFx(t, db)
		pol, err := f.svc.ResolvePathPolicy(f.ctx(), maintPolicyReq(f.owner, "", "r-maint"))
		must(t, "resolve policy", err)
		fgPol, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{
			Owner: f.owner, Run: "r-fg",
		})
		must(t, "resolve fg policy", err)

		deniedCloud := []string{
			".agents/memories/global/summary.md",
			".agents/memories/Global/Summary.md",
			".agents/memories/_global/summary.md",
			".agents/memories/sections/work/summary.md",
			".agents/memories/sections/new/summary.md",
			".agents/memories/sections/global/summary.md",
			".agents/memories/sections/Work/Summary.MD",
		}
		for _, p := range []*toolrt.PathPolicy{pol, fgPol} {
			for _, sumPath := range deniedCloud {
				if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, sumPath); !errors.Is(err, toolrt.ErrPathDenied) {
					t.Fatalf("summary write %s err = %v, want ErrPathDenied", sumPath, err)
				}
				if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathRead, sumPath); err != nil {
					t.Fatalf("summary read %s err = %v, want nil", sumPath, err)
				}
			}
			if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, ".agents/memories/sections/work/cards/valid.md"); err != nil {
				t.Fatalf("card write failed: %v", err)
			}
		}

		// Legacy read path (ParseCard) remains lenient on non-numeric source seqs
		// so historical cards stay visible, while malformed cards fail ParseCard.
		legacyNullSeq := []byte("---\nid: \"c-legacy\"\ntitle: \"Legacy\"\nsummary: \"legacy\"\nsources:\n  - tree_id: \"t1\"\n    branch_id: \"b1\"\n    from_seq: \"?\"\n    to_seq: null\n---\n\nbody\n")
		if card, err := domain.ParseCard(legacyNullSeq); err != nil || card.ID != "c-legacy" {
			t.Fatalf("ParseCard on legacy non-numeric source seqs = (%+v, %v), want lenient success", card, err)
		}
		if _, err := domain.ParseCard([]byte("no frontmatter")); !errors.Is(err, domain.ErrInvalidCard) {
			t.Fatalf("ParseCard on malformed card = %v, want ErrInvalidCard", err)
		}

		// Foreground non-memory writes pass untouched.
		if err := fgPol.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "notes/raw.md"); err != nil {
			t.Fatalf("foreground non-memory write rejected: %v", err)
		}

		// 2. Desktop (Local) deployment form enforces the exact same DenyWrite rules.
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		fl := newFxWith(t, db, func(d app.Deps) app.Deps { d.Cloud = local; return d })
		polWorld, err := fl.svc.ResolvePathPolicy(fl.ctx(), maintPolicyReq(fl.owner, "", "r-local"))
		must(t, "world policy", err)
		for _, rel := range []string{"global/summary.md", "Global/Summary.md", "sections/new/summary.md"} {
			if err := polWorld.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, filepath.Join(root, rel)); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("world summary write %s err = %v, want ErrPathDenied", rel, err)
			}
		}
		if err := polWorld.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, filepath.Join(root, "global/cards/valid.md")); err != nil {
			t.Fatalf("world valid card write err = %v, want nil", err)
		}
	})
}

// Citation tracking parses standard Markdown links [Title](rel/path.md),
// verifies the target card exists in the store (rejecting hallucinated paths),
// upserts card stats even when no prior read row existed, and deduplicates
// citations per run so PostRun retries never double-count.
func TestPostRunMarkdownLinkCitationUpsertAndDedup(t *testing.T) {
	t.Parallel()
	matrix.Run(t, libAllMigs, func(t *testing.T, db store.DB) {
		l := newLibFx(t, db)
		l.enable(true)

		// Seed three real cards; third is referenced via a non-memory space:/ URI
		// (outside .agents/memories/) which must NOT count as a memory citation.
		l.putCard("global/cards/editor.md", domain.Card{
			ID: "c-editor", Title: "Editor", Summary: "Uses Neovim", Origin: domain.OriginBackground, UpdatedAt: start, Body: "Neovim.",
		})
		l.putCard("sections/work/cards/deploy.md", domain.Card{
			ID: "c-deploy", Title: "Deploy", Summary: "Deploys via Makefile", Origin: domain.OriginBackground, UpdatedAt: start, Body: "Makefile.",
		})
		l.putCard("global/cards/decoy.md", domain.Card{
			ID: "c-decoy", Title: "Decoy", Summary: "Not cited", Origin: domain.OriginBackground, UpdatedAt: start, Body: "Decoy.",
		})

		// Record a foreground run whose assistant reply cites both real cards
		// via Markdown links (with spaces in title & fragment anchor), one
		// hallucinated card path, and one space:/ URI outside .agents/memories/.
		runID := kernel.RunID("r-cite-" + uniq())
		reply := "Based on [My Editor Preference](global/cards/editor.md) and [Deploy Guide](sections/work/cards/deploy.md#steps), " +
			"plus [Ghost](global/cards/nonexistent.md) and [Other](space:/global/cards/decoy.md), here is your answer."
		br, _ := l.seedBranch("cite", []wire.Entry{
			wire.Node{ID: kernel.NodeID("u-" + uniq()), Role: wire.RoleUser, Origin: wire.Origin{Run: runID}, Parts: wire.Parts{wire.Text{Text: "How should I deploy?"}}},
			wire.Node{ID: kernel.NodeID("a-" + uniq()), Role: wire.RoleAssistant, Origin: wire.Origin{Run: runID}, Parts: wire.Parts{wire.Text{Text: reply}}},
		})

		payload, err := json.Marshal(app.Task{
			Owner: l.owner, ScopeID: domain.DefaultScopeID, Epoch: l.state().ResetEpoch,
			Branch: br, Run: runID, Model: "test-model", Succeeded: true,
		})
		must(t, "encode postrun", err)

		// Run PostRun twice (simulating a retry): cited_count must stay 1 for real cards
		// and 0 (absent) for the hallucinated card.
		for attempt := range 2 {
			out := l.svc.PostRun(l.ctx(), workapp.AttemptInput{Payload: payload})
			if out.Kind != workdomain.OutcomeSucceeded {
				t.Fatalf("PostRun attempt %d = %+v", attempt+1, out)
			}
		}

		for _, realPath := range []string{"global/cards/editor.md", "sections/work/cards/deploy.md"} {
			st, found := cardStatsOf(l.fx, realPath)
			if !found || st.CitedCount != 1 {
				t.Fatalf("card %s stats = (%+v, found=%v), want cited_count=1", realPath, st, found)
			}
		}
		for _, ignored := range []string{"global/cards/nonexistent.md", "global/cards/decoy.md"} {
			if _, found := cardStatsOf(l.fx, ignored); found {
				t.Fatalf("ignored/non-memory path %s unexpectedly created a stats row", ignored)
			}
		}
	})
}

// Neither LibrarianSystemPrompt nor the pure-pull maintenance user prompt
// injects a dynamic "Current UTC time:" header (preserving prompt cache prefix),
// while pulled ReadSession items carry grounded UTC createdAt timestamps.
func TestMaintenancePromptInjectsGroundedTimestamps(t *testing.T) {
	t.Parallel()
	matrix.Run(t, libAllMigs, func(t *testing.T, db store.DB) {
		l := newLibFx(t, db)
		l.enable(true)

		// Static system prompt must not contain dynamic current-time lines.
		sysPrompt := domain.LibrarianSystemPrompt("")
		if strings.Contains(sysPrompt, "Current UTC time:") {
			t.Fatalf("LibrarianSystemPrompt must not include dynamic Current UTC time:\n%s", sysPrompt)
		}

		br, head := l.seedBranch("ts", []wire.Entry{
			uNode("I moved to Kyoto yesterday."),
			aNode("Noted!"),
		})
		req, ok := l.scheduleAndMaintain(br)
		if !ok {
			t.Fatal("librarian run not dispatched")
		}
		if strings.Contains(req.prompt, "Current UTC time:") {
			t.Fatalf("maintenance prompt must not inject Current UTC time header:\n%s", req.prompt)
		}
		if !strings.Contains(req.prompt, "ReadSession(") || !strings.Contains(req.prompt, string(br)) {
			t.Fatalf("maintenance prompt missing ReadSession pull coordinates:\n%s", req.prompt)
		}
		pulled := l.pullRangeJSON(br, 2, head, false)
		if !strings.Contains(pulled, `"at":"20`) || !strings.Contains(pulled, "I moved to Kyoto yesterday.") {
			t.Fatalf("pulled ReadSession items missing grounded UTC at timestamp:\n%s", pulled)
		}
	})
}
