package domain

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const validSummary = "v1\n\n## User Profile\nA user.\n## User preferences\nConcise.\n## General Tips\nCheck sources.\n## What's in Memory\nNo history yet.\n"

func ptr[T any](v T) *T { return &v }

func workspace(files map[string]string) *Workspace {
	m := map[string][]byte{}
	for p, s := range files {
		m[p] = []byte(s)
	}
	return NewWorkspace(m)
}

// The templates are upstream's bytes; a changed one fails here.
func TestOriginalTemplateHashes(t *testing.T) {
	hashes := map[string]string{
		"ad_hoc_instructions":         "d36a36083d92f9d44efbd95e0e4b6e81d7d149e812f2bca2009b6dd4b8aa93e7",
		"consolidation_v2":            "7334fdb4aa5d958bcff54568a375d0b0145c19a611a1a22faa6bf251a46a5f0e",
		"read_path_v2":                "2f81fa2e89f341a1b7b3cf11ee7b855087c4ab84ddad920980475465ef28ff27",
		"stage_one_input_v2":          "8fd4bb25fe6bd746b2d46ad841ac3a195d220c3da0cb9230615e2347c6ef853e",
		"stage_one_system_v2":         "334c0d51a2c63bd317dac074155fb3ecf0a56af8b00657736bab9c74222372b4",
		"extensions_folder_structure": "fb89c0fd6ebcd82154479826bec6e71399fd29c40d3ad7b381bdc26305c41a4c",
		"extensions_primary_inputs":   "c09dfe0c976b421ae93f52db1c36023ced6e5bbc2d69bd4b11eb45ea6f2885eb",
	}
	for name, want := range hashes {
		body, err := Template(name)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256([]byte(body))) != want {
			t.Errorf("template changed: %s", name)
		}
	}
}

func TestContextTruncationAndValidation(t *testing.T) {
	if got := TruncateTokens("abcdefghij", 1); got != "ab…2 tokens truncated…ij" {
		t.Fatal(got)
	}
	fragments := ReadContext(strings.Repeat("中文", 3000), CloudRoot)
	if len(fragments) < 2 {
		t.Fatal("not chunked")
	}
	for _, part := range fragments {
		if len(part) > 8900 || !utf8.ValidString(part) {
			t.Fatal("invalid fragment")
		}
	}
	if len(ReadContext(" \n", CloudRoot)) != 0 {
		t.Fatal("empty context injected")
	}
	if !ValidSummary(validSummary) || ValidSummary(strings.Replace(validSummary, "v1", "v2", 1)) ||
		ValidSummary(validSummary+strings.Repeat("x", 10000)) || ValidSummary(strings.Replace(validSummary, "## General Tips", "", 1)) {
		t.Fatal("invalid validation")
	}
}

func TestFilesBoundariesAndPagination(t *testing.T) {
	w := workspace(map[string]string{"a.md": "one\ntwo\nthree\n", "dir/b.md": "inside", ".hidden/secret": "secret"})
	b := Backend{Files: w}
	ctx := context.Background()
	first, err := b.List(ctx, ListRequest{MaxResults: ptr(1)})
	if err != nil || len(first.Entries) != 1 || first.Entries[0].Path != "a.md" || !first.Truncated {
		t.Fatal(first, err)
	}
	second, err := b.List(ctx, ListRequest{Cursor: first.NextCursor})
	if err != nil || len(second.Entries) == 0 || second.Entries[0].Path != "dir" {
		t.Fatal(second, err)
	}
	for _, e := range second.Entries {
		if strings.HasPrefix(e.Path, ".") {
			t.Fatal("hidden entry listed", e)
		}
	}
	for _, p := range []string{"../x", "/etc/passwd", ".hidden/secret", ".git/HEAD"} {
		if _, err := b.Read(ctx, ReadRequest{Path: p}); err == nil {
			t.Error("escaped:", p)
		}
	}
	if _, err := b.Read(ctx, ReadRequest{Path: WorkspaceRoot + "/../x"}); err == nil {
		t.Error("escaped through the absolute root")
	}
	if got, err := b.Read(ctx, ReadRequest{Path: WorkspaceRoot + "/dir/b.md"}); err != nil || got.Content != "inside" {
		t.Fatal("absolute path within the root", got, err)
	}
	read, err := b.Read(ctx, ReadRequest{Path: "a.md", LineOffset: ptr(2), MaxLines: ptr(1)})
	if err != nil || read.Content != "two\n" || !read.Truncated {
		t.Fatal(read, err)
	}
	end, err := b.Read(ctx, ReadRequest{Path: "a.md", LineOffset: ptr(4)})
	if err != nil || end.Content != "" {
		t.Fatal(end, err)
	}
	if _, err := b.List(ctx, ListRequest{Cursor: ptr("99")}); err == nil {
		t.Fatal("cursor accepted")
	}
	if _, err := b.Read(ctx, ReadRequest{Path: "missing.md"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("missing file", err)
	}
}

// A large diff is read to its last line page by page.
func TestLargeFilePagesToTheEnd(t *testing.T) {
	var big strings.Builder
	for i := range 100000 {
		fmt.Fprintf(&big, "line %d\n", i)
	}
	b := Backend{Files: workspace(map[string]string{"big.md": big.String()})}
	offset := 1
	for {
		got, err := b.Read(context.Background(), ReadRequest{Path: "big.md", LineOffset: ptr(offset), MaxLines: ptr(20000)})
		if err != nil {
			t.Fatal(err)
		}
		if !got.Truncated {
			if !strings.HasSuffix(got.Content, "line 99999\n") {
				t.Fatal("last page", got.Content[max(len(got.Content)-40, 0):])
			}
			return
		}
		offset += strings.Count(got.Content, "\n")
	}
}

func TestSearchModesAndNormalization(t *testing.T) {
	b := Backend{Files: workspace(map[string]string{"a.md": "foo-bar\nBar\nfoo\nnot relevant\nFOO bar\n"})}
	ctx := context.Background()
	found, err := b.Search(ctx, SearchRequest{Queries: []string{"foobar"}, Normalized: true})
	if err != nil || len(found.Matches) != 1 || found.Matches[0].MatchLine != 1 {
		t.Fatal(found, err)
	}
	found, err = b.Search(ctx, SearchRequest{Queries: []string{"foo", "bar"}, CaseSensitive: ptr(false), MatchMode: &MatchMode{Type: "all_within_lines", LineCount: 3}})
	if err != nil || len(found.Matches) != 3 || found.Matches[0].MatchLine != 1 || found.Matches[1].MatchLine != 2 || found.Matches[2].MatchLine != 5 {
		t.Fatal(found, err)
	}
	pg, err := b.Search(ctx, SearchRequest{Queries: []string{"foo"}, MaxResults: ptr(1)})
	if err != nil || !pg.Truncated {
		t.Fatal(pg, err)
	}
	next, err := b.Search(ctx, SearchRequest{Queries: []string{"foo"}, Cursor: pg.NextCursor})
	if err != nil || len(next.Matches) != 1 || next.Matches[0].MatchLine != 3 {
		t.Fatal(next, err)
	}
}

func TestNotesCreateOnceAndNames(t *testing.T) {
	b := Backend{Files: workspace(nil)}
	ctx := context.Background()
	r := NoteRequest{Filename: "2026-10-17T10-00-00-preference.md", Note: "remember this"}
	if err := b.AddNote(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := b.AddNote(ctx, r); !errors.Is(err, fs.ErrExist) {
		t.Fatal("second note with the same name", err)
	}
	for _, bad := range []NoteRequest{{Filename: "../escape.md", Note: "x"}, {Filename: "2026-10-17T10-00-00-Upper.md", Note: "x"}, {Filename: "2026-10-17T10-00-00-ok.md", Note: " "}} {
		var in InputError
		if err := b.AddNote(ctx, bad); !errors.As(err, &in) {
			t.Fatal("accepted", bad, err)
		}
	}
}

func TestWorkspaceBaselineAndRollouts(t *testing.T) {
	ctx := context.Background()
	w := NewWorkspace(nil)
	base := w.Files()
	if d := DiffFiles(base, w.Files()); d.Changed() {
		t.Fatal(d)
	}
	_ = w.Write(ctx, SummaryFile, []byte(validSummary))
	_ = w.Write(ctx, NotesDir+"/2026-01-01T00-00-00-note.md", []byte("note"))
	outputs := []Stage1Output{{ThreadID: "0194f5a6-89ab-7cde-8123-456789abcdef", SourceUpdatedAt: 123, Summary: "facts",
		RolloutPath: "/real/history", CWD: "/real/work", Slug: "Unsafe Slug/With Spaces"}}
	if filename := RolloutFilename(outputs[0]); filename != "2025-02-11T15-35-19-jqmb-unsafe_slug_with_spaces.md" {
		t.Fatal(filename)
	}
	w.SyncRollouts(outputs, 256)
	d := DiffFiles(base, w.Files())
	if !d.Changed() || !strings.Contains(d.Unified, "thread_id:") || strings.Contains(d.Unified, "\nindex ") {
		t.Fatal(d)
	}
	w.WriteDiff(d)
	if err := w.Validate(); err != nil {
		t.Fatal(err)
	}
	w.RemoveDiff()
	base = w.Files()
	if _, ok := base[DiffFile]; ok {
		t.Fatal("diff file in the baseline")
	}
	w.SyncRollouts(nil, 256)
	d = DiffFiles(base, w.Files())
	if !strings.Contains(d.Status, "D\trollout_summaries/") {
		t.Fatal(d)
	}
	if NewWorkspace(map[string][]byte{SummaryFile: []byte("v2\n")}).Validate() == nil || NewWorkspace(nil).Validate() == nil {
		t.Fatal("invalid summary validated")
	}
}

// The baseline is the bytes themselves: line endings are kept and diffed.
func TestBaselineUsesRawBytes(t *testing.T) {
	base := map[string][]byte{SummaryFile: []byte("first\r\nsecond\r\n")}
	d := DiffFiles(base, map[string][]byte{SummaryFile: []byte("first\r\nnew\r\n")})
	if d.Status != "M\t"+SummaryFile+"\n" || !strings.Contains(d.Unified, "-second\r\n") || !strings.Contains(d.Unified, "+new\r\n") {
		t.Fatal(d)
	}
}

func TestDiffHunks(t *testing.T) {
	var old, cur []string
	for i := range 20 {
		old = append(old, fmt.Sprintf("l%d\n", i))
	}
	cur = append(cur, old...)
	cur[2], cur[15] = "changed2\n", "changed15\n"
	d := DiffFiles(map[string][]byte{"f.md": []byte(strings.Join(old, ""))}, map[string][]byte{"f.md": []byte(strings.Join(cur, "")), "n.md": []byte("x")})
	want := "@@ -1,6 +1,6 @@\n l0\n l1\n-l2\n+changed2\n l3\n l4\n l5\n@@ -13,7 +13,7 @@\n l12\n l13\n l14\n-l15\n+changed15\n l16\n l17\n l18\n"
	if !strings.Contains(d.Unified, want) {
		t.Fatal(d.Unified)
	}
	if !strings.Contains(d.Unified, "new file mode 100644\n--- /dev/null\n+++ b/n.md\n@@ -0,0 +1 @@\n+x\n\\ No newline at end of file\n") {
		t.Fatal(d.Unified)
	}
}

func TestExtensionsAndResourcePruning(t *testing.T) {
	w := workspace(map[string]string{InstructionsFile: "user instructions",
		"extensions/ad_hoc/resources/2026-03-31T12-00-00-old.md": "x", "extensions/ad_hoc/resources/2026-03-31T12-00-01-new.md": "x",
		NotesDir + "/2020-01-01T00-00-00-note.md": "x", "extensions/ignored/resources/2020-01-01T00-00-00-old.md": "x"})
	w.PruneResources(time.Date(2026, 4, 14, 12, 0, 0, 0, time.UTC))
	files := w.Files()
	if _, ok := files["extensions/ad_hoc/resources/2026-03-31T12-00-00-old.md"]; ok {
		t.Fatal("cutoff retained")
	}
	for _, p := range []string{"extensions/ad_hoc/resources/2026-03-31T12-00-01-new.md", NotesDir + "/2020-01-01T00-00-00-note.md", "extensions/ignored/resources/2020-01-01T00-00-00-old.md"} {
		if _, ok := files[p]; !ok {
			t.Fatal(p)
		}
	}
}

func TestCitationIDsOnlyFromBlocks(t *testing.T) {
	id := "0194f5a6-89ab-7cde-8123-456789abcdef"
	if len(CitationThreadIDs("plain "+id)) != 0 {
		t.Fatal("plain UUID counted")
	}
	got := CitationThreadIDs("<oai-mem-citation><rollout_ids>\n" + id + "\n" + strings.ToUpper(id) + "\ninvalid\n</rollout_ids></oai-mem-citation><memory_citation><thread_ids>" + id + "</thread_ids></memory_citation>")
	if len(got) != 1 || got[0] != id {
		t.Fatal(got)
	}
}

func TestConfigBounds(t *testing.T) {
	c := DefaultConfig()
	if c.Enabled || !c.GenerateMemories || !c.UseMemories || c.DedicatedTools || c.MaxRolloutsPerStartup != 2 || c.MaxUnusedDays != 30 {
		t.Fatalf("defaults %+v", c)
	}
	c.MaxRolloutsPerStartup, c.MaxRawMemoriesForConsolidation, c.MinRolloutIdleHours = 500, 0, 0
	c.Normalize()
	if c.MaxRolloutsPerStartup != 128 || c.MaxRawMemoriesForConsolidation != 1 || c.MinRolloutIdleHours != 1 {
		t.Fatalf("bounds %+v", c)
	}
}
