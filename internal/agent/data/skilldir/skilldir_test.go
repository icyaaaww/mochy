package skilldir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mochyai/mochy/internal/agent/domain"
)

func md(name, desc, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body)}
}

func names(d *Dir) []domain.SkillName {
	var out []domain.SkillName
	for _, f := range d.List() {
		out = append(out, f.Name)
	}
	return out
}

func TestScanLenient(t *testing.T) {
	fsys := fstest.MapFS{
		"pdf/SKILL.md":          md("pdf", "PDF tools", "use pdftotext"),
		"pdf/scripts/run.sh":    {Data: []byte("#!/bin/sh")},
		"pdf/references/a.md":   {Data: []byte("a")},
		"pdf/scripts/sub/x.txt": {Data: []byte("deep")},
		"renamed/SKILL.md":      md("real-name", "Declared name wins", "b"),
		"broken/SKILL.md":       {Data: []byte("no front matter")},
		"nodesc/SKILL.md":       md("nodesc", "", "b"),
		"long/SKILL.md":         md("long", strings.Repeat("d", 1100), "b"),
		"empty/README.md":       {Data: []byte("not a skill")},
		".git/SKILL.md":         md("git", "never", "b"),
		"loose.md":              {Data: []byte("a file, not a dir")},
	}
	d := Scan(Root{FS: fsys, Base: "/opt/skills"})
	if got, want := names(d), []domain.SkillName{"long", "pdf", "real-name"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("skills = %v, want %v", got, want)
	}
	pdf := d.List()[1]
	if pdf.BasePath != filepath.Join("/opt/skills", "pdf") || !reflect.DeepEqual(pdf.Resources, []string{"scripts/run.sh", "references/a.md"}) {
		t.Fatalf("pdf = %+v", pdf)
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
		real.BasePath != filepath.Join("/opt/skills", "renamed") {
		t.Fatalf("real-name = %+v", real)
	}
	list := d.List()
	list[1].Resources[0] = "changed"
	if d.List()[1].Resources[0] != "scripts/run.sh" {
		t.Fatal("List aliases the catalog")
	}
}

func TestScanLaterRootWins(t *testing.T) {
	a := fstest.MapFS{"pdf/SKILL.md": md("pdf", "first", "b"), "sql/SKILL.md": md("sql", "only a", "b")}
	b := fstest.MapFS{"pdf/SKILL.md": md("pdf", "second", "b")}
	d := Scan(Root{FS: a, Base: "/a"}, Root{FS: b})
	if got := names(d); !reflect.DeepEqual(got, []domain.SkillName{"pdf", "sql"}) {
		t.Fatalf("skills = %v", got)
	}
	if pdf := d.List()[0]; !strings.Contains(string(pdf.Content), "second") || pdf.BasePath != "" {
		t.Fatalf("pdf = %+v", pdf)
	}
	if ps := d.Problems(); len(ps) != 1 || ps[0].Name != "pdf" || !errors.Is(ps[0].Err, domain.ErrSkillWarning) ||
		!strings.Contains(ps[0].Err.Error(), "/a/pdf") {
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
	if sql.BasePath != filepath.Join(two, "sql") || !reflect.DeepEqual(sql.Resources, []string{"scripts/q.sql"}) {
		t.Fatalf("sql = %+v", sql)
	}
	if len(d.Problems()) != 0 || len(Open("").List()) != 0 {
		t.Fatalf("problems = %+v", d.Problems())
	}
}
