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
	rundomain "github.com/mochyai/mochy/internal/run/domain"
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

// Write-time card validation rejects malformed YAML, cards exceeding
// MaxCardBytes (16 KiB), and non-numeric source seqs across both maintenance
// and foreground runs, and across both Cloud and Desktop (Local) deployment
// forms, with zero S3/disk scans (so migrating a card across sections works).
func TestMaintenanceWriteTimeCardValidation(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		// 1. Cloud deployment form (maintenance & foreground).
		f := newFx(t, db)
		pol, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{
			Owner: f.owner, Run: "r-maint", RunKind: string(rundomain.KindMemoryMaintenance),
		})
		must(t, "resolve policy", err)
		fgPol, err := f.svc.ResolvePathPolicy(f.ctx(), toolrt.PathPolicyReq{
			Owner: f.owner, Run: "r-fg", RunKind: string(rundomain.KindUser),
		})
		must(t, "resolve fg policy", err)

		for _, p := range []*toolrt.PathPolicy{pol, fgPol} {
			// Malformed YAML rejected.
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/bad.md", []byte("no frontmatter")); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("malformed card write err = %v, want ErrPathDenied", err)
			}

			// Oversize (> 16 KiB) rejected.
			oversize := append([]byte("---\nid: \"c-big\"\ntitle: \"Big\"\nsummary: \"big\"\n---\n\n"), []byte(strings.Repeat("x", domain.MaxCardBytes+100))...)
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/big.md", oversize); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("oversize card write err = %v, want ErrPathDenied", err)
			}

			// Non-numeric source from_seq / to_seq rejected strictly.
			badSeq := []byte("---\nid: \"c-seq\"\ntitle: \"Seq\"\nsummary: \"seq\"\nsources:\n  - {tree_id: \"t1\", branch_id: \"b1\", from_seq: \"abc\", to_seq: 10}\n---\n\nbody\n")
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/bad-seq.md", badSeq); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("non-numeric from_seq write err = %v, want ErrPathDenied", err)
			}
			badToSeq := []byte("---\nid: \"c-seq2\"\ntitle: \"Seq2\"\nsummary: \"seq2\"\nsources:\n  - tree_id: \"t1\"\n    branch_id: \"b1\"\n    from_seq: 2\n    to_seq: \"NaN\"\n---\n\nbody\n")
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/bad-toseq.md", badToSeq); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("non-numeric to_seq write err = %v, want ErrPathDenied", err)
			}
			negCoord := []byte("---\nid: \"c-neg\"\ntitle: \"Neg\"\nsummary: \"neg\"\nsources:\n  - {tree_id: \"t1\", branch_id: \"b1\", from_seq: 1, to_seq: -5, idx: -1}\n---\n\nbody\n")
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/neg.md", negCoord); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("negative source coords write err = %v, want ErrPathDenied", err)
			}
			unclosed := []byte("---\nid: \"c-unclosed\"\ntitle: \"U\"\nsummary: \"u\"\nsources: [{branch_id: \"b1\"\n---\n\nbody\n")
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/unclosed.md", unclosed); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("unclosed inline source write err = %v, want ErrPathDenied", err)
			}

			// Both foreground and maintenance runs deny writing summary.md.
			for _, sumPath := range []string{".agents/memories/global/summary.md", ".agents/memories/sections/work/summary.md"} {
				if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, sumPath, []byte("agent rewrite")); !errors.Is(err, toolrt.ErrPathDenied) {
					t.Fatalf("summary write %s err = %v, want ErrPathDenied", sumPath, err)
				}
			}

			// Case-insensitive path check prevents macOS/Windows case-variant bypasses.
			if err := p.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/Global/Cards/BadCase.md", []byte("no frontmatter")); !errors.Is(err, toolrt.ErrPathDenied) {
				t.Fatalf("case-variant card write err = %v, want ErrPathDenied", err)
			}
		}

		// Legacy read path (ParseCard) remains lenient on non-numeric source seqs
		// so historical cards stay visible in summaries, vectors, and recall,
		// while ValidateCardStrict rejects them on new writes.
		legacyNullSeq := []byte("---\nid: \"c-legacy\"\ntitle: \"Legacy\"\nsummary: \"legacy\"\nsources:\n  - tree_id: \"t1\"\n    branch_id: \"b1\"\n    from_seq: \"?\"\n    to_seq: null\n---\n\nbody\n")
		if card, err := domain.ParseCard(legacyNullSeq); err != nil || card.ID != "c-legacy" {
			t.Fatalf("ParseCard on legacy non-numeric source seqs = (%+v, %v), want lenient success", card, err)
		}
		if err := domain.ValidateCardStrict(legacyNullSeq); !errors.Is(err, domain.ErrInvalidCard) {
			t.Fatalf("ValidateCardStrict on legacy non-numeric source seqs = %v, want ErrInvalidCard", err)
		}

		// Foreground non-card writes (including outside memory root) pass untouched.
		if err := fgPol.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, "notes/raw.md", []byte("plain text without frontmatter")); err != nil {
			t.Fatalf("foreground non-memory write rejected: %v", err)
		}

		// Valid card (including migrating same ID to a section) succeeds with zero I/O.
		validRaw, err := domain.FormatCard(domain.Card{
			ID: "c-valid-1", Title: "Valid", Summary: "valid", Origin: domain.OriginBackground,
			Sources: []domain.CardSource{{TreeID: "t1", BranchID: "b1", FromSeq: 2, ToSeq: 8}}, Body: "body",
		})
		must(t, "format valid", err)
		if err := pol.CheckWrite(f.ctx(), toolrt.PathSpaceCloud, ".agents/memories/sections/work/cards/valid.md", validRaw); err != nil {
			t.Fatalf("valid card write failed: %v", err)
		}

		// 2. Desktop (Local) deployment form enforces the exact same rules.
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "NewLocal", err)
		fl := newFxWith(t, db, func(d app.Deps) app.Deps { d.Cloud = local; return d })
		polWorld, err := fl.svc.ResolvePathPolicy(fl.ctx(), toolrt.PathPolicyReq{
			Owner: fl.owner, Run: "r-local", RunKind: string(rundomain.KindMemoryMaintenance),
		})
		must(t, "world policy", err)
		if err := polWorld.CheckWrite(fl.ctx(), toolrt.PathSpaceWorld, filepath.Join(root, "global/cards/bad.md"), []byte("bad")); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Fatalf("world invalid card err = %v, want ErrPathDenied", err)
		}
		if err := polWorld.CheckWrite(fl.ctx(), toolrt.PathSpaceWorld, filepath.Join(root, "global/cards/valid.md"), validRaw); err != nil {
			t.Fatalf("world valid card err = %v", err)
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

// Evidence entries carry per-entry UTC timestamps (at=...), while neither
// LibrarianSystemPrompt nor the maintenance user prompt injects a dynamic
// "Current UTC time:" header.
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

		br, _ := l.seedBranch("ts", []wire.Entry{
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
		if !strings.Contains(req.prompt, ", at=20") {
			t.Fatalf("maintenance prompt missing per-entry UTC timestamp:\n%s", req.prompt)
		}
	})
}
