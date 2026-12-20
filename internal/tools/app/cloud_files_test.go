//go:build darwin || linux

package app_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

type cloudSession struct {
	e       *env
	space   *memSpace
	results []tool.FileResult
}

func newCloudSession(t *testing.T, sp *memSpace) *cloudSession {
	t.Helper()
	var cs app.CloudSpace
	if sp != nil {
		cs = sp
	}
	e := newEnv(t, generalTools(app.GeneralDeps{CloudSpace: cs}))
	return &cloudSession{e: e, space: sp}
}

// callNoWorld invokes name with World == nil, proving cloud operations run
// without provisioning an execution environment.
func (s *cloudSession) callNoWorld(t *testing.T, name string, a map[string]any) toolrt.Outcome {
	t.Helper()
	inv := s.e.inv(name, jsonArgs(a))
	inv.World = nil
	inv.Files = tool.Collect(s.results)
	o := s.e.exec(t, inv)
	s.results = append(s.results, tool.FileResult{CallID: string(inv.Exec), State: o.File, Notices: o.Notices})
	return o
}

// callWithWorld invokes name with an active World attached.
func (s *cloudSession) callWithWorld(t *testing.T, name string, a map[string]any) toolrt.Outcome {
	t.Helper()
	inv := s.e.inv(name, jsonArgs(a))
	inv.Files = tool.Collect(s.results)
	o := s.e.exec(t, inv)
	s.results = append(s.results, tool.FileResult{CallID: string(inv.Exec), State: o.File, Notices: o.Notices})
	return o
}

// Cloud Read returns a real FileState Witness bound to (space_id, rel_path,
// entry_token), detects unchanged repeats, marks truncated reads, and
// invalidates witnesses when the mounted space ID changes.
func TestCloudReadWitnessAndSpaceBinding(t *testing.T) {
	sp := newMemSpace()
	sp.seed("docs/note.md", "alpha\nbeta\n")
	s := newCloudSession(t, sp)

	o := s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("docs/note.md")))
	wantExact(t, o, false, "1\talpha\n2\tbeta")
	if o.File == nil {
		t.Fatal("cloud Read returned nil FileState")
	}
	wantTok := string(sp.tokens["docs/note.md"])
	if o.File.World != "space:space-1" || o.File.Path != "docs/note.md" || o.File.Version != wantTok || o.File.Truncated {
		t.Fatalf("FileState = %+v, want world=space:space-1 path=docs/note.md version=%q", o.File, wantTok)
	}

	// Repeating the same Read on an unchanged file points back.
	repeat := s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("docs/note.md")))
	wantExact(t, repeat, false, domain.RepeatReadText)
	if repeat.File != nil {
		t.Fatalf("repeat Read FileState = %+v, want nil", repeat.File)
	}

	// Switching to a different cloud space invalidates the prior space's Witness.
	sp.setSpaceID("space-2")
	blocked := s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("docs/note.md"), "content", "new\n"))
	wantText(t, blocked, true, notRead)
	if got, _ := sp.contentOf("docs/note.md"); got != "alpha\nbeta\n" {
		t.Fatalf("cross-space write mutated file: %q", got)
	}

	// Reading in space-2 binds a fresh Witness to space-2 and authorizes Write.
	o2 := s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("docs/note.md")))
	if o2.IsError || o2.File == nil || o2.File.World != "space:space-2" {
		t.Fatalf("space-2 Read = %+v", o2.File)
	}
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("docs/note.md"), "content", "updated\n")),
		false, "has been updated successfully.")
	if got, _ := sp.contentOf("docs/note.md"); got != "updated\n" {
		t.Fatalf("content = %q", got)
	}
}

// A truncated cloud Read (> 120KB without limit) records Truncated=true and
// does not authorize Write or Edit until an explicit ranged Read succeeds.
func TestCloudTruncatedReadDoesNotAuthorize(t *testing.T) {
	sp := newMemSpace()
	big := strings.Repeat("line\n", 30_000) // ~150KB
	sp.seed("big.txt", big)
	s := newCloudSession(t, sp)

	o := s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("big.txt")))
	if o.IsError || o.File == nil || !o.File.Truncated {
		t.Fatalf("expected truncated FileState, got %+v (err=%v)", o.File, o.IsError)
	}
	putsBefore := sp.puts.Load()
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("big.txt"), "content", "small\n")),
		true, domain.ErrTruncatedRead.Error())
	wantText(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", resourceuri.FormatSpace("big.txt"), "old_string", "line", "new_string", "row")),
		true, domain.ErrTruncatedRead.Error())
	if sp.puts.Load() != putsBefore {
		t.Fatalf("refused writes called PutExpected %d times", sp.puts.Load()-putsBefore)
	}

	// Explicit range Read authorizes subsequent Write.
	ranged := s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("big.txt"), "offset", 1, "limit", 5))
	if ranged.IsError || ranged.File == nil || ranged.File.Truncated {
		t.Fatalf("ranged Read = %+v (err=%v)", ranged.File, ranged.IsError)
	}
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("big.txt"), "content", "small\n")),
		false, "has been updated successfully.")
	if got, _ := sp.contentOf("big.txt"); got != "small\n" {
		t.Fatalf("content = %q", got)
	}
}

// Cloud Write works without a World, uses strict CAS (empty expected on create,
// matching token on overwrite), preserves CRLF, skips no-ops, refuses blind or
// stale writes, and voids baselines on unconfirmed failures.
func TestCloudWriteStrictCAS(t *testing.T) {
	sp := newMemSpace()
	s := newCloudSession(t, sp)
	p := resourceuri.FormatSpace("notes/new.md")

	// Create new file with no World and no prior Read.
	created := s.callNoWorld(t, app.ToolWriteFile, args("file_path", p, "content", "hello\r\nworld\n"))
	wantExact(t, created, false, "File created successfully at: "+p+domain.FileStateCurrent)
	if created.File == nil || created.File.World != "space:space-1" || created.File.Path != "notes/new.md" || created.File.Version == "" {
		t.Fatalf("created FileState = %+v", created.File)
	}
	if got, _ := sp.contentOf("notes/new.md"); got != "hello\nworld\n" {
		t.Fatalf("new file should normalize to LF, got %q", got)
	}

	// Blind write of an existing file without a Witness fails with 0 GETs and 0 PUTs.
	sp.seed("notes/existing.md", "orig\n")
	gets0, puts0 := sp.gets.Load(), sp.puts.Load()
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/existing.md"), "content", "x")),
		true, notRead)
	if sp.gets.Load() != gets0 || sp.puts.Load() != puts0 {
		t.Fatalf("blind Write did I/O: gets=%d puts=%d", sp.gets.Load()-gets0, sp.puts.Load()-puts0)
	}

	// CRLF preservation & no-op detection on overwrite.
	sp.seed("notes/crlf.txt", "one\r\ntwo\r\n")
	s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("notes/crlf.txt")))
	putsBeforeNoop := sp.puts.Load()
	wantExact(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/crlf.txt"), "content", "one\ntwo\n")),
		false, "No changes: "+resourceuri.FormatSpace("notes/crlf.txt")+" already has the requested content.")
	if sp.puts.Load() != putsBeforeNoop {
		t.Fatalf("no-op Write issued a Put")
	}
	wantExact(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/crlf.txt"), "content", "one\nthree\n")),
		false, "The file "+resourceuri.FormatSpace("notes/crlf.txt")+" has been updated successfully."+domain.FileStateCurrent)
	if got, _ := sp.contentOf("notes/crlf.txt"); got != "one\r\nthree\r\n" {
		t.Fatalf("CRLF not preserved: %q", got)
	}

	// Concurrent creation race: another writer creates the path right before
	// PutExpected(..., "") runs -> must fail with ErrModifiedSinceRead and NOT overwrite.
	sp.beforePutExpected = func() {
		sp.beforePutExpected = nil
		sp.seed("notes/race-create.md", "winner\n")
	}
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/race-create.md"), "content", "loser\n")),
		true, domain.ErrModifiedSinceRead.Error())
	if got, _ := sp.contentOf("notes/race-create.md"); got != "winner\n" {
		t.Fatalf("create race overwrote winner: %q", got)
	}

	// Concurrent overwrite race: another writer updates the path between Read and
	// PutExpected(..., witnessToken) -> must fail with ErrModifiedSinceRead and NOT overwrite.
	sp.seed("notes/race-update.md", "v1\n")
	s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("notes/race-update.md")))
	sp.beforePutExpected = func() {
		sp.beforePutExpected = nil
		sp.seed("notes/race-update.md", "concurrent-v2\n")
	}
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/race-update.md"), "content", "stale-write\n")),
		true, domain.ErrModifiedSinceRead.Error())
	if got, _ := sp.contentOf("notes/race-update.md"); got != "concurrent-v2\n" {
		t.Fatalf("update race overwrote concurrent-v2: %q", got)
	}

	// Unconfirmed write (transport error after landing) returns Invalid FileState,
	// voiding earlier baselines so subsequent Write/Edit require a fresh Read.
	sp.seed("notes/unconfirmed.md", "v1\n")
	s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("notes/unconfirmed.md")))
	sp.failAfterPut = true
	unc := s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("notes/unconfirmed.md"), "content", "v2\n"))
	sp.failAfterPut = false
	wantText(t, unc, true, "Write not confirmed for "+resourceuri.FormatSpace("notes/unconfirmed.md"))
	if unc.File == nil || !unc.File.Invalid {
		t.Fatalf("unconfirmed write FileState = %+v, want Invalid=true", unc.File)
	}
	wantText(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", resourceuri.FormatSpace("notes/unconfirmed.md"), "old_string", "v2", "new_string", "v3")),
		true, notRead)
}

// Cloud Edit works without a World, re-matches against external changes and
// commits with Expected = latest_token, shows the external diff, refuses
// concurrent races without overwriting, and serializes parallel edits in a run.
func TestCloudEditExternalChangeAndCAS(t *testing.T) {
	sp := newMemSpace()
	sp.seed("cards/topic.md", "target\nother\n")
	s := newCloudSession(t, sp)
	p := resourceuri.FormatSpace("cards/topic.md")

	// Blind Edit fails.
	wantText(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", p, "old_string", "target", "new_string", "edited")),
		true, notRead)

	// Read establishes Witness and seenFiles baseline.
	s.callNoWorld(t, app.ToolReadFile, args("file_path", p))

	// External writer changes an unrelated line.
	sp.seed("cards/topic.md", "target\nTHIRD PARTY\n")

	// Write must refuse the external change.
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", p, "content", "clobber\n")),
		true, domain.ErrModifiedSinceRead.Error())

	// Edit re-matches against latest content, shows external diff, and commits with latest token.
	ed := s.callNoWorld(t, app.ToolEditFile, args("file_path", p, "old_string", "target", "new_string", "edited"))
	for _, want := range []string{
		"has been updated successfully",
		"changed on disk",
		"Here are the changes:\n@@ -1,2 +1,2 @@\n target\n-other\n+THIRD PARTY",
	} {
		wantText(t, ed, false, want)
	}
	if strings.Contains(text(ed), "file state is current") {
		t.Fatalf("edit over external change claimed state is current: %q", text(ed))
	}
	if got, _ := sp.contentOf("cards/topic.md"); got != "edited\nTHIRD PARTY\n" {
		t.Fatalf("content = %q", got)
	}
	if ed.File == nil || ed.File.Version != string(sp.tokens["cards/topic.md"]) {
		t.Fatalf("Edit FileState = %+v, want version %q", ed.File, sp.tokens["cards/topic.md"])
	}

	// Edit is now the latest baseline, so a chained Edit succeeds cleanly.
	wantExact(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", p, "old_string", "THIRD PARTY", "new_string", "kept")),
		false, "The file "+p+" has been updated successfully."+domain.FileStateCurrent)
	if got, _ := sp.contentOf("cards/topic.md"); got != "edited\nkept\n" {
		t.Fatalf("content = %q", got)
	}

	// If external change removes old_string, Edit fails and still shows the external diff.
	sp.seed("cards/topic.md", "completely different\n")
	noMatch := s.callNoWorld(t, app.ToolEditFile, args("file_path", p, "old_string", "edited", "new_string", "x"))
	wantText(t, noMatch, true, "changed on disk")
	wantText(t, noMatch, true, "Here are the changes:")
	if got, _ := sp.contentOf("cards/topic.md"); got != "completely different\n" {
		t.Fatalf("failed edit mutated content: %q", got)
	}

	// If another writer races between Edit's Read and PutExpected, PutExpected
	// fails with ErrVersionConflict -> ErrModifiedSinceRead (never overwrites).
	s.callNoWorld(t, app.ToolReadFile, args("file_path", p))
	sp.beforePutExpected = func() {
		sp.beforePutExpected = nil
		sp.seed("cards/topic.md", "raced\n")
	}
	wantText(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", p, "old_string", "completely", "new_string", "totally")),
		true, domain.ErrModifiedSinceRead.Error())
	if got, _ := sp.contentOf("cards/topic.md"); got != "raced\n" {
		t.Fatalf("edit race overwrote raced content: %q", got)
	}

	// Empty old_string creates a missing cloud file without a World.
	newP := resourceuri.FormatSpace("cards/created.md")
	wantExact(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", newP, "old_string", "", "new_string", "fresh\n")),
		false, "The file "+newP+" has been updated successfully."+domain.FileStateCurrent)
	if got, _ := sp.contentOf("cards/created.md"); got != "fresh\n" {
		t.Fatalf("created content = %q", got)
	}
	// Empty old_string on a non-empty existing file fails with ErrFileExists.
	wantText(t, s.callNoWorld(t, app.ToolEditFile, args("file_path", newP, "old_string", "", "new_string", "again\n")),
		true, domain.ErrFileExists.Error())
}

// Two concurrent cloud Edits handed the same witness serialize on the cloud
// file lock, and both land: the second applies over the first's write, as
// an Edit applies over any change since the model read the file.
func TestCloudConcurrentEditsSerialize(t *testing.T) {
	sp := newMemSpace()
	sp.seed("shared.txt", "first\nsecond\n")
	s := newCloudSession(t, sp)
	p := resourceuri.FormatSpace("shared.txt")
	s.callNoWorld(t, app.ToolReadFile, args("file_path", p))

	firstRead := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	sp.beforeRead = func() {
		if calls.Add(1) == 1 {
			firstRead <- struct{}{}
			<-release
		}
	}

	var invs []toolrt.Invocation
	for _, word := range []string{"first", "second"} {
		inv := s.e.inv(app.ToolEditFile, jsonArgs(args("file_path", p, "old_string", word, "new_string", strings.ToUpper(word))))
		inv.World = nil
		inv.Files = tool.Collect(s.results)
		invs = append(invs, inv)
	}
	var wg sync.WaitGroup
	outs := make([]toolrt.Outcome, 2)
	wg.Go(func() { outs[0] = s.e.exec(t, invs[0]) })
	<-firstRead
	wg.Go(func() { outs[1] = s.e.exec(t, invs[1]) })
	close(release)
	wg.Wait()

	for i, o := range outs {
		wantText(t, o, false, "has been updated")
		if o.File == nil {
			t.Fatalf("edit %d missing FileState", i)
		}
	}
	wantOneChangedNote(t, outs)
	if got, _ := sp.contentOf("shared.txt"); got != "FIRST\nSECOND\n" {
		t.Fatalf("content = %q, want FIRST\\nSECOND\\n", got)
	}
}

// Cloud Glob runs without a World via Space.Walk (DB metadata only, zero object
// GETs), supports path and pattern prefixes, sorts oldest first, and stops early
// at GlobMaxResults.
func TestCloudGlobMetadataOnlyAndBounded(t *testing.T) {
	sp := newMemSpace()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sp.seedAt(".agents/memories/global/summary.md", "g", base.Add(3*time.Second))
	sp.seedAt(".agents/memories/global/cards/a.md", "a", base.Add(1*time.Second))
	sp.seedAt(".agents/memories/sections/work/summary.md", "w", base.Add(2*time.Second))
	sp.seedAt(".agents/memories/sections/work/notes.txt", "n", base.Add(4*time.Second))
	sp.seedAt("other/readme.md", "o", base)
	s := newCloudSession(t, sp)

	// path = space:/... with relative pattern.
	o := s.callNoWorld(t, app.ToolGlob, args("pattern", "**/*.md", "path", resourceuri.FormatSpace(".agents/memories")))
	want := strings.Join([]string{
		resourceuri.FormatSpace(".agents/memories/global/cards/a.md"),
		resourceuri.FormatSpace(".agents/memories/sections/work/summary.md"),
		resourceuri.FormatSpace(".agents/memories/global/summary.md"),
	}, "\n")
	wantExact(t, o, false, want)

	// pattern = space:/... without path.
	o2 := s.callNoWorld(t, app.ToolGlob, args("pattern", resourceuri.FormatSpace(".agents/memories/**/*.md")))
	wantExact(t, o2, false, want)

	// Root glob with brace expansion.
	o3 := s.callNoWorld(t, app.ToolGlob, args("pattern", "**/*.{txt,md}", "path", resourceuri.FormatSpace("")))
	if o3.IsError || !strings.Contains(text(o3), resourceuri.FormatSpace("other/readme.md")) ||
		!strings.Contains(text(o3), resourceuri.FormatSpace(".agents/memories/sections/work/notes.txt")) {
		t.Fatalf("root glob = %q (err=%v)", text(o3), o3.IsError)
	}

	// Empty prefix returns "No files found" (not an error).
	wantExact(t, s.callNoWorld(t, app.ToolGlob, args("pattern", "*.md", "path", resourceuri.FormatSpace("missing/prefix"))),
		false, "No files found")

	// Naming an exact file as path returns "Path is not a directory".
	wantExact(t, s.callNoWorld(t, app.ToolGlob, args("pattern", "*", "path", resourceuri.FormatSpace("other/readme.md"))),
		true, errText("Path is not a directory: "+resourceuri.FormatSpace("other/readme.md")))

	// A space pattern with a native path is refused cleanly.
	wantText(t, s.callNoWorld(t, app.ToolGlob, args("pattern", resourceuri.FormatSpace("*.md"), "path", "/tmp")),
		true, "the path must be a space:/ reference too")

	// Zero OSS object GETs across every cloud Glob call!
	if sp.gets.Load() != 0 {
		t.Fatalf("cloud Glob performed %d object GETs, want 0", sp.gets.Load())
	}
	if sp.walks.Load() == 0 {
		t.Fatal("cloud Glob did not call Space.Walk")
	}
}

// Cloud Glob truncates at GlobMaxResults and stops walking early instead of
// enumerating the entire space.
func TestCloudGlobTruncationStopsWalkEarly(t *testing.T) {
	sp := newMemSpace()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 150 {
		sp.seedAt(fmt.Sprintf("dir/f%03d.md", i), "x", base.Add(time.Duration(i)*time.Second))
	}
	var visited atomic.Int32
	counting := &countingWalkSpace{memSpace: sp, visited: &visited}
	e := newEnv(t, generalTools(app.GeneralDeps{CloudSpace: counting}))

	inv := e.inv(app.ToolGlob, jsonArgs(args("pattern", "*.md", "path", resourceuri.FormatSpace("dir"))))
	inv.World = nil
	o := e.exec(t, inv)
	if o.IsError {
		t.Fatalf("Glob failed: %s", text(o))
	}
	lines := strings.Split(text(o), "\n")
	if len(lines) != domain.GlobMaxResults+1 ||
		lines[0] != resourceuri.FormatSpace("dir/f000.md") ||
		lines[domain.GlobMaxResults-1] != resourceuri.FormatSpace("dir/f099.md") ||
		lines[domain.GlobMaxResults] != "(Results are truncated. Consider using a more specific path or pattern.)" {
		t.Fatalf("got %d lines: first=%q last=%q", len(lines), lines[0], lines[len(lines)-1])
	}
	if visited.Load() > domain.GlobMaxResults+1 {
		t.Fatalf("Walk visited %d entries, want early stop at %d", visited.Load(), domain.GlobMaxResults+1)
	}
	if sp.gets.Load() != 0 {
		t.Fatalf("cloud Glob performed %d object GETs, want 0", sp.gets.Load())
	}
}

type countingWalkSpace struct {
	*memSpace
	visited *atomic.Int32
}

func (c *countingWalkSpace) Walk(ctx context.Context, o kernel.OwnerID, p filesdomain.Path, fn func(filesdomain.EntryView) error) error {
	return c.memSpace.Walk(ctx, o, p, func(e filesdomain.EntryView) error {
		c.visited.Add(1)
		return fn(e)
	})
}

// Grep searches native World paths (and text attachment:/ handles without a
// World): native paths fail with ErrNeedsWorld when no World is attached, and
// space:/ paths are rejected with clear guidance to use Copy (with or without a
// World) without touching cloud objects.
func TestGrepRejectsCloudPathsWithCloudPullHint(t *testing.T) {
	sp := newMemSpace()
	sp.seed("notes/a.md", "needle\n")
	s := newCloudSession(t, sp)

	// Without a World: native path requires an environment.
	wantText(t, s.callNoWorld(t, app.ToolGrep, args("pattern", "needle", "path", ".")),
		true, domain.ErrNeedsWorld.Error())

	// Without a World: space:/ path is rejected with Copy guidance directly.
	oNoWorld := s.callNoWorld(t, app.ToolGrep, args("pattern", "needle", "path", resourceuri.FormatSpace("notes")))
	wantText(t, oNoWorld, true, domain.ToolCopy)
	wantText(t, oNoWorld, true, "not File Space (space:/)")

	// With a World: Grep rejects cloud paths and points to Copy.
	o := s.callWithWorld(t, app.ToolGrep, args("pattern", "needle", "path", resourceuri.FormatSpace("notes")))
	wantText(t, o, true, domain.ToolCopy)
	wantText(t, o, true, "not File Space (space:/)")
	if sp.gets.Load() != 0 {
		t.Fatalf("Grep touched cloud objects: gets=%d", sp.gets.Load())
	}
}

// When CloudSpace is nil (e.g. cloud space disabled), Read, Write, Edit, and
// Glob on cloud paths all report cloud space unavailable cleanly.
func TestCloudToolsUnavailableWhenDisabled(t *testing.T) {
	s := newCloudSession(t, nil)
	p := resourceuri.FormatSpace("notes/a.md")
	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
	}{
		{"read", app.ToolReadFile, args("file_path", p)},
		{"write", app.ToolWriteFile, args("file_path", p, "content", "x")},
		{"edit", app.ToolEditFile, args("file_path", p, "old_string", "a", "new_string", "b")},
		{"glob path", app.ToolGlob, args("pattern", "*.md", "path", resourceuri.FormatSpace("notes"))},
		{"glob pattern", app.ToolGlob, args("pattern", resourceuri.FormatSpace("notes/*.md"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantText(t, s.callNoWorld(t, tc.tool, tc.args), true, "File Space is unavailable")
		})
	}
}

// Cloud paths with invalid segments, directories, or protected-prefix errors
// fail cleanly without touching unrelated files.
func TestCloudPathValidationAndProtectedPrefix(t *testing.T) {
	sp := newMemSpace()
	s := newCloudSession(t, sp)

	wantText(t, s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace(""))), true, "is a directory")
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("dir/"), "content", "x")), true, "is a directory")
	wantText(t, s.callNoWorld(t, app.ToolWriteFile, args("file_path", "space:/../escape.md", "content", "x")), true, "dot segment")
	wantText(t, s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("missing.md"))), true, "File does not exist")

	// Protected prefix refusal is returned directly without voiding baselines.
	sp.seed("protected.md", "v1\n")
	s.callNoWorld(t, app.ToolReadFile, args("file_path", resourceuri.FormatSpace("protected.md")))
	sp.putErr = filesdomain.ErrProtectedPrefix
	refused := s.callNoWorld(t, app.ToolWriteFile, args("file_path", resourceuri.FormatSpace("protected.md"), "content", "v2\n"))
	sp.putErr = nil
	wantText(t, refused, true, filesdomain.ErrProtectedPrefix.Error())
	if refused.File != nil {
		t.Fatalf("definite refusal returned FileState %+v, want nil", refused.File)
	}
}

// Overwriting a cloud file larger than MaxFileBytes with empty content must
// still write (never misclassified as a no-op because readRaw skipped the body).
func TestCloudWriteOverwriteOversizedWithEmpty(t *testing.T) {
	sp := newMemSpace()
	s := newCloudSession(t, sp)
	p := resourceuri.FormatSpace("huge.txt")

	huge := strings.Repeat("a", domain.MaxFileBytes+1)
	created := s.callNoWorld(t, app.ToolWriteFile, args("file_path", p, "content", huge))
	if created.IsError || created.File == nil {
		t.Fatalf("create huge file failed: %+v", created)
	}

	putsBefore := sp.puts.Load()
	getsBefore := sp.gets.Load()
	cleared := s.callNoWorld(t, app.ToolWriteFile, args("file_path", p, "content", ""))
	wantExact(t, cleared, false, "The file "+p+" has been updated successfully."+domain.FileStateCurrent)
	if sp.puts.Load() != putsBefore+1 {
		t.Fatalf("overwrite huge with empty did %d puts, want 1", sp.puts.Load()-putsBefore)
	}
	if sp.gets.Load() != getsBefore {
		t.Fatalf("overwrite huge with empty did %d gets, want 0", sp.gets.Load()-getsBefore)
	}
	if got, ok := sp.contentOf("huge.txt"); !ok || got != "" {
		t.Fatalf("content = %q (ok=%v), want empty string", got, ok)
	}
}
