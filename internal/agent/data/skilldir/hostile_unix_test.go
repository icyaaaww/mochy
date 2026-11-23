//go:build unix

package skilldir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
)

// What a scan does with the files an operator, or a tool that wrote them,
// can put in a skills directory: links out of it, a manifest too big or not
// text, a name that tries to walk out of its directory. Open never fails and
// never panics; the rest is what it does today.
//
// 钉待定行为：CONV-C4-14 — the link cases below pin today's behavior (a
// link inside a skill is followed, a link to a skill directory is not
// scanned, a linked resource file is listed). Whether a skill may reach
// outside its directory is undecided; SKILLS_DIRS is the operator's own
// setting, so nothing here refuses. What the cases do hold is that a
// manifest's name is only a name: the skill's BasePath stays the scanned
// directory, however the name is written.
func TestScanHostileFiles(t *testing.T) {
	outside, root := t.TempDir(), t.TempDir()
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(name string) string { return "---\nname: " + name + "\ndescription: d\n---\nbody\n" }

	write(filepath.Join(root, "plain", "SKILL.md"), manifest("plain"))
	// A skill directory that is a link to a directory outside.
	write(filepath.Join(outside, "ext", "SKILL.md"), manifest("ext"))
	link(filepath.Join(outside, "ext"), filepath.Join(root, "linkdir"))
	// A SKILL.md that is a link to a file outside.
	write(filepath.Join(outside, "secret.txt"), manifest("fromfile"))
	write(filepath.Join(root, "linkfile", "keep"), "")
	link(filepath.Join(outside, "secret.txt"), filepath.Join(root, "linkfile", "SKILL.md"))
	// A resource directory that is a link to a directory outside, holding a
	// resource file that is itself a link to a file outside.
	write(filepath.Join(root, "linkres", "SKILL.md"), manifest("linkres"))
	write(filepath.Join(outside, "files", "leak.txt"), "x")
	link(filepath.Join(outside, "files"), filepath.Join(root, "linkres", "scripts"))
	write(filepath.Join(outside, "reference.txt"), "y")
	if err := os.MkdirAll(filepath.Join(root, "linkres", "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(outside, "reference.txt"), filepath.Join(root, "linkres", "references", "leak.txt"))
	// A manifest far past the description limit, one whose whole body is far
	// past the body limit, and one that is not text.
	write(filepath.Join(root, "big", "SKILL.md"), "---\nname: big\ndescription: "+strings.Repeat("x", 1<<20)+"\n---\nb\n")
	hugeBody := "---\nname: huge\ndescription: d\n---\n" + strings.Repeat("h", 10<<20)
	write(filepath.Join(root, "huge", "SKILL.md"), hugeBody)
	write(filepath.Join(root, "binary", "SKILL.md"), "---\nname: binary\ndescription: \xff\xfe\n---\nb\n")
	// A manifest whose name tries to walk out of the skill directory.
	write(filepath.Join(root, "traversal", "SKILL.md"), manifest("../../etc/passwd"))

	d := Open(root)
	got := map[domain.SkillName]string{}
	byName := map[domain.SkillName][]string{}
	for _, f := range d.List() {
		got[f.Name] = filepath.Base(f.BasePath)
		byName[f.Name] = f.ResolveResources()
	}
	want := map[domain.SkillName]string{"plain": "plain", "fromfile": "linkfile", "linkres": "linkres",
		"big": "big", "huge": "huge", "../../etc/passwd": "traversal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("skills = %v, want %v: a linked skill directory is not scanned, a linked SKILL.md is read, "+
			"and a manifest that is not UTF-8 is left out", got, want)
	}
	if res := byName["linkres"]; !reflect.DeepEqual(res, []string{"scripts/leak.txt", "references/leak.txt"}) {
		t.Errorf("linkres resources = %v, want the files of the linked directories", res)
	}
	for _, f := range d.List() {
		switch f.Name {
		case "big":
			if len(f.Content) < 1<<20 {
				t.Errorf("big skill holds %d bytes, want its whole manifest", len(f.Content))
			}
		case "huge":
			if len(f.Content) != len(hugeBody) {
				t.Errorf("huge skill holds %d bytes, want its whole %d-byte manifest", len(f.Content), len(hugeBody))
			}
		case "../../etc/passwd":
			if rel, err := filepath.Rel(root, f.BasePath); err != nil || rel != "traversal" {
				t.Errorf("traversal skill BasePath = %q (%v relative to the root), want the scanned directory", f.BasePath, rel)
			}
		}
	}

	warned, failed := map[domain.SkillName]bool{}, map[domain.SkillName]bool{}
	for _, p := range d.Problems() {
		switch {
		case errors.Is(p.Err, domain.ErrSkillWarning):
			warned[p.Name] = true
		case errors.Is(p.Err, domain.ErrSkillManifest):
			failed[p.Name] = true
		default:
			t.Errorf("unexpected problem %+v", p)
		}
	}
	if !reflect.DeepEqual(warned, map[domain.SkillName]bool{"big": true, "huge": true, "fromfile": true,
		"../../etc/passwd": true}) {
		t.Errorf("warned = %v: the oversized description, the oversized body, the name that differs from its "+
			"directory and the name that tries to walk out", warned)
	}
	if !reflect.DeepEqual(failed, map[domain.SkillName]bool{"binary": true}) {
		t.Errorf("failed = %v, want the manifest that is not UTF-8", failed)
	}
}
