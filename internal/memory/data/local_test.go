package data_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Local satisfies the app.Cloud contract on a local directory: lazy root
// creation, identical SHA-256 tokens across List and Read, CAS create/update/
// delete, empty parent pruning, hidden/traversal/symlink defenses, and
// single-winner concurrent creation.
func TestLocalStorageContract(t *testing.T) {
	ctx := context.Background()
	owner := kernel.OwnerID("local-owner")

	if _, err := memorydata.NewLocal(""); err == nil {
		t.Fatal("NewLocal(\"\") = nil, want error")
	}
	if _, err := memorydata.NewLocal("   "); err == nil {
		t.Fatal("NewLocal(blank) = nil, want error")
	}

	rootDir := filepath.Join(t.TempDir(), "memories")
	local, err := memorydata.NewLocal(rootDir)
	must(t, "NewLocal", err)
	if local.LocalRoot() != rootDir {
		t.Fatalf("LocalRoot() = %q, want %q", local.LocalRoot(), rootDir)
	}

	// Missing root: empty list, ErrNotExist on read/delete, root stays absent.
	listed, err := local.List(ctx, owner)
	if err != nil || len(listed) != 0 {
		t.Fatalf("List missing root = (%v, %v), want empty", listed, err)
	}
	if _, _, err := local.Read(ctx, owner, domain.SummaryFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read missing root = %v, want fs.ErrNotExist", err)
	}
	if err := local.Delete(ctx, owner, domain.SummaryFile, "tok"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Delete missing root = %v, want fs.ErrNotExist", err)
	}
	// Non-empty expected on absent root/parent is ErrConflict without creating dirs.
	if err := local.Write(ctx, owner, "nested/missing.md", []byte("v1"), "nonexistent-tok"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("Write absent root with token = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(rootDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root dir created on failed CAS write: %v", err)
	}

	// Create, read, list token parity, and conflict on duplicate create.
	must(t, "create summary", local.Write(ctx, owner, domain.SummaryFile, []byte("hello"), ""))
	body, tok1, err := local.Read(ctx, owner, domain.SummaryFile)
	if err != nil || string(body) != "hello" || tok1 == "" {
		t.Fatalf("Read = (%q, %q, %v)", body, tok1, err)
	}
	listed, err = local.List(ctx, owner)
	if err != nil || listed[domain.SummaryFile] != tok1 {
		t.Fatalf("List token = %q (all=%v, err=%v), want %q", listed[domain.SummaryFile], listed, err, tok1)
	}
	if err := local.Write(ctx, owner, domain.SummaryFile, []byte("dup"), ""); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("duplicate create = %v, want ErrConflict", err)
	}

	// Stale token update conflicts; matching token replaces atomically.
	if err := local.Write(ctx, owner, domain.SummaryFile, []byte("v2"), "wrong-token"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("stale update = %v, want ErrConflict", err)
	}
	must(t, "update summary", local.Write(ctx, owner, domain.SummaryFile, []byte("hello v2"), tok1))
	body2, tok2, err := local.Read(ctx, owner, domain.SummaryFile)
	if err != nil || string(body2) != "hello v2" || tok2 == tok1 {
		t.Fatalf("Read after update = (%q, %q, %v)", body2, tok2, err)
	}

	// Nested file create, directory reads return ErrNotExist, CAS delete prunes empty parents.
	notePath := domain.NotesDir + "/2026-11-01T12-00-00-tabs.md"
	must(t, "create note", local.Write(ctx, owner, notePath, []byte("prefer tabs"), ""))
	if _, _, err := local.Read(ctx, owner, domain.NotesDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read directory = %v, want fs.ErrNotExist", err)
	}
	if err := local.Delete(ctx, owner, domain.NotesDir, tok2); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Delete directory = %v, want fs.ErrNotExist", err)
	}
	_, noteTok, err := local.Read(ctx, owner, notePath)
	must(t, "read note", err)
	if err := local.Delete(ctx, owner, notePath, ""); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("Delete with empty token = %v, want ErrConflict", err)
	}
	if err := local.Delete(ctx, owner, notePath, "wrong"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("Delete with wrong token = %v, want ErrConflict", err)
	}
	must(t, "delete note", local.Delete(ctx, owner, notePath, noteTok))
	if _, err := os.Stat(filepath.Join(rootDir, "extensions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty parent dir extensions still exists after delete: %v", err)
	}
	if _, err := os.Stat(rootDir); err != nil {
		t.Fatalf("root dir should remain after pruning children: %v", err)
	}

	// Missing parent on CAS update returns ErrConflict without creating parent dirs.
	if err := local.Write(ctx, owner, "ghost/sub/file.md", []byte("x"), "stale-tok"); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("Write missing parent with token = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "ghost")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing parent dir created on failed CAS write: %v", err)
	}

	// Hidden files and directories are invisible to List and refused by Read/Write/Delete.
	must(t, "mkdir .git", os.MkdirAll(filepath.Join(rootDir, ".git"), 0o700))
	must(t, "write .git/HEAD", os.WriteFile(filepath.Join(rootDir, ".git", "HEAD"), []byte("ref: main"), 0o600))
	must(t, "write .DS_Store", os.WriteFile(filepath.Join(rootDir, ".DS_Store"), []byte("x"), 0o600))
	if runtime.GOOS != "windows" {
		// Valid Unix filenames containing backslashes are filtered by List to match localPath.
		must(t, "write backslash file", os.WriteFile(filepath.Join(rootDir, `odd\name.md`), []byte("x"), 0o600))
		must(t, "mkdir backslash dir", os.MkdirAll(filepath.Join(rootDir, `odd\dir`), 0o700))
		must(t, "write backslash dir file", os.WriteFile(filepath.Join(rootDir, `odd\dir`, "a.md"), []byte("x"), 0o600))
	}
	listed, err = local.List(ctx, owner)
	if err != nil || len(listed) != 1 || listed[domain.SummaryFile] != tok2 {
		t.Fatalf("List leaked hidden or backslash entries: %v, err=%v", listed, err)
	}
	for _, hidden := range []string{".git/HEAD", ".DS_Store", "sub/.hidden.md"} {
		if _, _, err := local.Read(ctx, owner, hidden); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read(%q) = %v, want fs.ErrNotExist", hidden, err)
		}
		if err := local.Write(ctx, owner, hidden, []byte("x"), ""); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Write(%q) = %v, want fs.ErrNotExist", hidden, err)
		}
		if err := local.Delete(ctx, owner, hidden, "tok"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Delete(%q) = %v, want fs.ErrNotExist", hidden, err)
		}
	}

	// Invalid / traversal paths are refused.
	for _, bad := range []string{"", "/", "/etc/passwd", "../outside.md", "a/../../outside.md", `a\b.md`, "bad\x00name.md"} {
		if _, _, err := local.Read(ctx, owner, bad); err == nil {
			t.Errorf("Read(%q) = nil, want error", bad)
		}
		if err := local.Write(ctx, owner, bad, []byte("x"), ""); err == nil {
			t.Errorf("Write(%q) = nil, want error", bad)
		}
		if _, err := local.PrepareWrite(ctx, owner, bad, []byte("x"), ""); err == nil {
			t.Errorf("PrepareWrite(%q) = nil, want error", bad)
		}
		if err := local.Delete(ctx, owner, bad, "tok"); err == nil {
			t.Errorf("Delete(%q) = nil, want error", bad)
		}
	}

	// Symlinks inside the root (to outside or sibling files/dirs) are ignored and never traversed.
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "secret.md")
		must(t, "write outside", os.WriteFile(outside, []byte("secret"), 0o600))
		must(t, "symlink outside file", os.Symlink(outside, filepath.Join(rootDir, "leak.md")))
		must(t, "symlink inside file", os.Symlink(domain.SummaryFile, filepath.Join(rootDir, "alias.md")))
		must(t, "symlink outside dir", os.Symlink(filepath.Dir(outside), filepath.Join(rootDir, "outlink")))
		must(t, "mkdir realdir", os.MkdirAll(filepath.Join(rootDir, "realdir"), 0o700))
		must(t, "write realdir/a.md", os.WriteFile(filepath.Join(rootDir, "realdir", "a.md"), []byte("real"), 0o600))
		must(t, "symlink inside dir", os.Symlink("realdir", filepath.Join(rootDir, "diralias")))

		listed, err = local.List(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"leak.md", "alias.md", "outlink/secret.md", "diralias/a.md"} {
			if _, ok := listed[forbidden]; ok {
				t.Errorf("List exposed symlinked path %q (listed=%v)", forbidden, listed)
			}
			if _, _, err := local.Read(ctx, owner, forbidden); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Read(%q) = %v, want fs.ErrNotExist", forbidden, err)
			}
			if err := local.Write(ctx, owner, forbidden, []byte("pwn"), ""); err == nil {
				t.Errorf("Write(%q) succeeded through symlink", forbidden)
			}
			if err := local.Delete(ctx, owner, forbidden, "tok"); err == nil {
				t.Errorf("Delete(%q) succeeded through symlink", forbidden)
			}
		}
		// Outside file must remain untouched.
		gotOutside, err := os.ReadFile(outside)
		if err != nil || string(gotOutside) != "secret" {
			t.Fatalf("outside file mutated: %q, %v", gotOutside, err)
		}
	}

	// Concurrent create race: exactly one winner, all others see ErrConflict.
	const racers = 12
	var wins, conflicts atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			err := local.Write(ctx, owner, "race/note.md", []byte(fmt.Sprintf("winner-%d", id)), "")
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, app.ErrConflict):
				conflicts.Add(1)
			default:
				t.Errorf("racer %d unexpected err: %v", id, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != racers-1 {
		t.Fatalf("concurrent create: wins=%d conflicts=%d, want 1 and %d", wins.Load(), conflicts.Load(), racers-1)
	}

	// Cancelled context fails without writing.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := local.Write(canceled, owner, "canceled.md", []byte("no"), ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Write with canceled ctx = %v, want context.Canceled", err)
	}
	if _, _, err := local.Read(ctx, owner, "canceled.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("canceled write persisted file: %v", err)
	}
}

// A reset that finishes after PrepareWrite returns but before the fenced Tx
// runs prevents an older generate task from writing instructions.md to local disk.
func TestLocalResetDuringGeneratePublication(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		f.enable(true)
		f.userRun("b", "r", "before reset")
		in, ok := f.claim(app.KindGenerate)
		if !ok {
			t.Fatal("no generate task")
		}
		dir := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(dir)
		must(t, "NewLocal", err)
		paused := pausedCloud{Cloud: local, prepared: make(chan struct{}), resume: make(chan struct{})}
		svc := app.New(f.cfg, app.Deps{
			DB: db, Bind: memorydata.Binder(db), Work: f.queue,
			Cloud: paused, Sources: f.src, Models: f.models, Clock: f.clock,
		})
		done := make(chan workdomain.Outcome, 1)
		go func() { done <- svc.Generate(t.Context(), in) }()
		select {
		case <-paused.prepared:
		case <-time.After(5 * time.Second):
			t.Fatal("generate did not prepare write")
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
		files, err := local.List(t.Context(), f.owner)
		if err != nil || len(files) != 0 {
			t.Fatalf("old generate wrote %v after reset (err=%v)", files, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fenced generate created root dir %s: %v", dir, err)
		}
	})
}

// Full memory pipeline over Local: seeds instructions.md on disk, extracts and
// consolidates into real Markdown files, injects LocalRoot (without cloud_pull
// or /cloud/) into ContextEpoch, protects concurrent user edits on disk via
// CAS conflict, and empties local files on Reset while preserving hidden .git.
func TestLocalMemoryPipelineEndToEnd(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		dir := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(dir)
		must(t, "NewLocal", err)

		f2 := newFxWithCloud(t, db, local)
		f2.enable(true)

		// First session + idle window + second session triggers stage1 + consolidation.
		f2.userRun("s1", "r1", "I prefer concise Go tests.")
		f2.drain()
		if _, err := os.Stat(filepath.Join(dir, domain.InstructionsFile)); err != nil {
			t.Fatalf("instructions.md not seeded on disk: %v", err)
		}
		f2.advance(7 * time.Hour)
		f2.userRun("s2", "r2", "Let's check memory.")
		f2.drain()

		// Summary and rollout summary exist on local disk as real Markdown files.
		diskSummary, err := os.ReadFile(filepath.Join(dir, domain.SummaryFile))
		if err != nil || !strings.Contains(string(diskSummary), "No history yet.") {
			t.Fatalf("disk memory_summary.md = (%q, %v)", diskSummary, err)
		}
		listed, err := local.List(f2.ctx(), f2.owner)
		must(t, "list local", err)
		hasRollout := false
		for p := range listed {
			if strings.HasPrefix(p, "rollout_summaries/") && strings.HasSuffix(p, ".md") {
				hasRollout = true
			}
		}
		if !hasRollout {
			t.Fatalf("no rollout_summaries/*.md on disk: %v", listed)
		}

		// Readiness reports ready on local files.
		rd, err := f2.svc.Readiness(f2.ctx(), f2.owner, 1)
		if err != nil || !rd.Ready || !rd.ValidSummary || rd.MaxThreadCount != 1 {
			t.Fatalf("Readiness = (%+v, %v), want ready=true valid=true count=1", rd, err)
		}

		// ContributeEpoch points at LocalRoot directly and omits cloud_pull/cloud_push
		// even when HasCloudSpace is true.
		frags, err := f2.contributeWithCloud("s3", "r3", true)
		must(t, "contribute", err)
		joined := strings.Join(frags, "\n")
		if !strings.Contains(joined, local.LocalRoot()+"/rollout_summaries/") || !strings.Contains(joined, local.LocalRoot()+"/extensions/ad_hoc/notes/") {
			t.Fatalf("local epoch fragments missing local base_path %q:\n%s", local.LocalRoot(), joined)
		}
		if strings.Contains(joined, "/cloud/") || strings.Contains(joined, "cloud_pull") || strings.Contains(joined, "cloud_push") {
			t.Fatalf("local epoch fragments leaked cloud guidance:\n%s", joined)
		}

		// User edits memory_summary.md directly on disk mid-consolidation ->
		// consolidation fails commit with ErrConflict and preserves the user's edit.
		userEdit := strings.Replace(validSummary, "No history yet.", "User manual edit.", 1)
		f2.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
			if err := os.WriteFile(filepath.Join(dir, domain.SummaryFile), []byte(userEdit), 0o600); err != nil {
				return err
			}
			return w.Write(ctx, domain.SummaryFile, []byte(strings.Replace(validSummary, "No history yet.", "Agent overwrite.", 1)))
		}
		f2.advance(7 * time.Hour)
		f2.userRun("s4", "r4", "Another idle session.")
		f2.run(app.KindGenerate)
		f2.run(app.KindStage1)
		out, ok := f2.run(app.KindConsolidate)
		if !ok || out.Kind != workdomain.OutcomeFailed || out.Class != app.ReasonCommit {
			t.Fatalf("consolidation over concurrent user edit = (%+v, %v), want failed %s", out, ok, app.ReasonCommit)
		}
		afterEdit, err := os.ReadFile(filepath.Join(dir, domain.SummaryFile))
		if err != nil || string(afterEdit) != userEdit {
			t.Fatalf("user edit on disk was clobbered: %q (err=%v)", afterEdit, err)
		}

		// Hidden .git survives Reset while all memory files and empty dirs are removed.
		must(t, "seed .git", os.MkdirAll(filepath.Join(dir, ".git"), 0o700))
		must(t, "seed .git/HEAD", os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: main"), 0o600))
		must(t, "reset", f2.svc.Reset(f2.ctx(), f2.owner))
		afterReset, err := local.List(f2.ctx(), f2.owner)
		if err != nil || len(afterReset) != 0 {
			t.Fatalf("local root after reset = (%v, %v), want empty", afterReset, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); err != nil {
			t.Fatalf("Reset deleted hidden .git/HEAD: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "rollout_summaries")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("empty rollout_summaries dir left behind after reset: %v", err)
		}
	})
}
