package skilldir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/agent/domain"
)

func mdText(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body
}

func names(d *Dir) []domain.SkillName {
	var out []domain.SkillName
	for _, f := range d.List() {
		out = append(out, f.Name)
	}
	return out
}

func TestScanLenient(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"pdf/SKILL.md":          mdText("pdf", "PDF tools", "use pdftotext"),
		"pdf/scripts/run.sh":    "#!/bin/sh",
		"pdf/references/a.md":   "a",
		"pdf/scripts/sub/x.txt": "deep",
		"renamed/SKILL.md":      mdText("real-name", "Declared name wins", "b"),
		"broken/SKILL.md":       "no front matter",
		"nodesc/SKILL.md":       mdText("nodesc", "", "b"),
		"long/SKILL.md":         mdText("long", strings.Repeat("d", 1100), "b"),
		"empty/README.md":       "not a skill",
		".git/SKILL.md":         mdText("git", "never", "b"),
		"loose.md":              "a file, not a dir",
	}
	for rel, content := range files {
		writeFile(t, filepath.Join(root, rel), content)
	}
	d := Open(root)
	if got, want := names(d), []domain.SkillName{"long", "pdf", "real-name"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("skills = %v, want %v", got, want)
	}
	pdf := d.List()[1]
	if pdf.BasePath != filepath.Join(root, "pdf") || !reflect.DeepEqual(pdf.ResolveResources(), []string{"scripts/run.sh", "references/a.md"}) {
		t.Fatalf("pdf = %+v, resources = %v", pdf, pdf.ResolveResources())
	}
	failed, warned := map[domain.SkillName]bool{}, map[domain.SkillName]bool{}
	for _, p := range d.Problems() {
		if errors.Is(p.Err, domain.ErrSkillWarning) {
			warned[p.Name] = true
		} else if errors.Is(p.Err, domain.ErrSkillManifest) {
			failed[p.Name] = true
		} else {
			t.Fatalf("unexpected problem %+v", p)
		}
	}
	if !reflect.DeepEqual(failed, map[domain.SkillName]bool{"broken": true, "nodesc": true}) {
		t.Fatalf("failed = %v", failed)
	}
	if !reflect.DeepEqual(warned, map[domain.SkillName]bool{"real-name": true, "long": true}) {
		t.Fatalf("warned = %v", warned)
	}
	if real := d.List()[2]; !strings.Contains(string(real.Content), "Declared name wins") ||
		real.BasePath != filepath.Join(root, "renamed") {
		t.Fatalf("real-name = %+v", real)
	}
	list := d.List()
	list[1].Parsed.Description = "mutated"
	if d.List()[1].Parsed.Description != "PDF tools" {
		t.Fatal("List aliases the catalog")
	}
}

func TestScanLaterRootWins(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(a, "pdf", "SKILL.md"), mdText("pdf", "first", "b"))
	writeFile(t, filepath.Join(a, "sql", "SKILL.md"), mdText("sql", "only a", "b"))
	writeFile(t, filepath.Join(b, "pdf", "SKILL.md"), mdText("pdf", "second", "b"))
	d := Open(a + "," + b)
	if got := names(d); !reflect.DeepEqual(got, []domain.SkillName{"pdf", "sql"}) {
		t.Fatalf("skills = %v", got)
	}
	if pdf := d.List()[0]; !strings.Contains(string(pdf.Content), "second") || pdf.BasePath != filepath.Join(b, "pdf") {
		t.Fatalf("pdf = %+v", pdf)
	}
	if ps := d.Problems(); len(ps) != 1 || ps[0].Name != "pdf" || !errors.Is(ps[0].Err, domain.ErrSkillWarning) ||
		!strings.Contains(ps[0].Err.Error(), filepath.Join(a, "pdf")) {
		t.Fatalf("override not reported: %+v", ps)
	}
}

func TestOpenSkillsDirs(t *testing.T) {
	one, two := t.TempDir(), t.TempDir()
	write := func(dir, rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(one, "pdf/SKILL.md", "---\nname: pdf\ndescription: one\n---\nb")
	write(two, "sql/SKILL.md", "---\nname: sql\ndescription: two\n---\nb")
	write(two, "sql/scripts/q.sql", "select 1")
	d := Open(" " + one + ", ," + filepath.Join(one, "missing") + "," + two)
	if got := names(d); !reflect.DeepEqual(got, []domain.SkillName{"pdf", "sql"}) {
		t.Fatalf("skills = %v", got)
	}
	sql := d.List()[1]
	if sql.Resources != nil {
		t.Fatalf("live List eagerly scanned resources: %+v", sql.Resources)
	}
	if sql.BasePath != filepath.Join(two, "sql") || !reflect.DeepEqual(sql.ResolveResources(), []string{"scripts/q.sql"}) {
		t.Fatalf("sql = %+v, resources = %v", sql, sql.ResolveResources())
	}
	if len(d.Problems()) != 0 || len(Open("").List()) != 0 {
		t.Fatalf("problems = %+v", d.Problems())
	}
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLiveCacheZeroReadsOnUnchangedAndLazyResources(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pdf", "SKILL.md"), "---\nname: pdf\ndescription: v1\n---\nbody v1")
	writeFile(t, filepath.Join(root, "pdf", "scripts", "run.sh"), "#!/bin/sh\n")
	writeFile(t, filepath.Join(root, "pdf", "references", "ref.md"), "ref")
	writeFile(t, filepath.Join(root, "broken", "SKILL.md"), "no front matter")

	d := Open(root)
	var readFileCalls atomic.Int64
	var resDirCalls atomic.Int64
	d.ops.readFile = func(p string) ([]byte, error) {
		readFileCalls.Add(1)
		return os.ReadFile(p)
	}
	d.ops.readDir = func(p string) ([]os.DirEntry, error) {
		base := filepath.Base(p)
		if base == "scripts" || base == "references" || base == "assets" {
			resDirCalls.Add(1)
		}
		return os.ReadDir(p)
	}

	// Second read with no changes performs zero ReadFile calls and zero
	// resource subdirectory scans, while keeping parsed Skill and problems.
	list := d.List()
	if readFileCalls.Load() != 0 {
		t.Fatalf("unchanged second List called ReadFile %d times, want 0", readFileCalls.Load())
	}
	if resDirCalls.Load() != 0 {
		t.Fatalf("catalog List scanned resource subdirs %d times, want 0", resDirCalls.Load())
	}
	if len(list) != 1 || list[0].Name != "pdf" || list[0].Parsed == nil || list[0].Parsed.Description != "v1" || list[0].Resources != nil {
		t.Fatalf("list = %+v", list)
	}
	if ps := d.Problems(); len(ps) != 1 || ps[0].Name != "broken" || !errors.Is(ps[0].Err, domain.ErrSkillManifest) {
		t.Fatalf("problems after cache hit = %+v", ps)
	}

	// On-demand resource resolution enumerates scripts/references/assets.
	gotRes := list[0].ResolveResources()
	if !reflect.DeepEqual(gotRes, []string{"scripts/run.sh", "references/ref.md"}) {
		t.Fatalf("ResolveResources = %v", gotRes)
	}
	if resDirCalls.Load() == 0 {
		t.Fatal("ResolveResources did not read resource subdirectories")
	}
}

func TestLiveCacheRefreshesOnEditAndDelete(t *testing.T) {
	root := t.TempDir()
	pdfMD := filepath.Join(root, "pdf", "SKILL.md")
	sqlMD := filepath.Join(root, "sql", "SKILL.md")
	writeFile(t, pdfMD, "---\nname: pdf\ndescription: desc1\n---\nbody1")
	writeFile(t, sqlMD, "---\nname: sql\ndescription: sql1\n---\nbody")

	d := Open(root)
	var readFileCalls atomic.Int64
	d.ops.readFile = func(p string) ([]byte, error) {
		readFileCalls.Add(1)
		return os.ReadFile(p)
	}

	// Unchanged: 0 reads.
	if got := names(d); !reflect.DeepEqual(got, []domain.SkillName{"pdf", "sql"}) || readFileCalls.Load() != 0 {
		t.Fatalf("initial cached List = %v, reads = %d", got, readFileCalls.Load())
	}

	// Edit with different size -> only edited skill is re-read.
	writeFile(t, pdfMD, "---\nname: pdf\ndescription: updated description\n---\nbody2")
	list := d.List()
	if readFileCalls.Load() != 1 {
		t.Fatalf("size-changed edit reads = %d, want 1", readFileCalls.Load())
	}
	if list[0].Parsed == nil || list[0].Parsed.Description != "updated description" || list[0].Parsed.Body != "body2" {
		t.Fatalf("pdf after size edit = %+v", list[0].Parsed)
	}

	// Edit with identical byte size and bumped mtime -> refreshed via mtime.
	writeFile(t, pdfMD, "---\nname: pdf\ndescription: changed description\n---\nbody3")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(pdfMD, future, future); err != nil {
		t.Fatal(err)
	}
	list = d.List()
	if readFileCalls.Load() != 2 {
		t.Fatalf("mtime-changed same-size edit reads = %d, want 2", readFileCalls.Load())
	}
	if list[0].Parsed == nil || list[0].Parsed.Description != "changed description" || list[0].Parsed.Body != "body3" {
		t.Fatalf("pdf after mtime edit = %+v", list[0].Parsed)
	}

	// Subsequent unchanged read does 0 more reads.
	_ = d.List()
	if readFileCalls.Load() != 2 {
		t.Fatalf("unchanged after edit reads = %d, want 2", readFileCalls.Load())
	}

	// Delete sql skill -> immediately absent and evicted from cache.
	if err := os.RemoveAll(filepath.Join(root, "sql")); err != nil {
		t.Fatal(err)
	}
	if got := names(d); !reflect.DeepEqual(got, []domain.SkillName{"pdf"}) {
		t.Fatalf("after delete = %v, want [pdf]", got)
	}
	d.mu.Lock()
	_, stale := d.cache[sqlMD]
	d.mu.Unlock()
	if stale {
		t.Fatal("deleted skill stayed in cache")
	}
}

func TestOpenDiscoversDirectoryCreatedLater(t *testing.T) {
	base := t.TempDir()
	missing := filepath.Join(base, ".agents", "skills")

	d := Open(missing)
	if got := d.List(); len(got) != 0 {
		t.Fatalf("before create: List = %+v, want empty", got)
	}
	if ps := d.Problems(); len(ps) != 0 {
		t.Fatalf("before create: Problems = %+v, want empty", ps)
	}

	// Create the directory and a skill after Open without restarting.
	writeFile(t, filepath.Join(missing, "hello", "SKILL.md"), "---\nname: hello\ndescription: greets\n---\nsay hi")
	list := d.List()
	if len(list) != 1 || list[0].Name != "hello" || list[0].Parsed == nil || list[0].Parsed.Description != "greets" {
		t.Fatalf("after create: List = %+v", list)
	}
	if list[0].BasePath != filepath.Join(missing, "hello") {
		t.Fatalf("BasePath = %q", list[0].BasePath)
	}

	// Nil receiver is safe.
	var nilDir *Dir
	if nilDir.List() != nil || nilDir.Problems() != nil {
		t.Fatal("nil Dir should return nil")
	}
}

func TestLiveConcurrentList(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "SKILL.md"), "---\nname: a\ndescription: alpha\n---\nbody")
	d := Open(root)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				list := d.List()
				for _, f := range list {
					_ = f.ResolveResources()
				}
				_ = d.Problems()
			}
		}()
	}
	wg.Wait()
}
