package tool

import (
	"context"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/memory/domain"
)

// hostilePaths are names that try to leave the memory root or reach what
// the root hides.
var hostilePaths = []string{
	"../outside.md",
	"a/../../outside.md",
	"a/b/../../../outside.md",
	"/etc/passwd",
	"//etc/passwd",
	domain.WorkspaceRoot + "/../outside.md",
	domain.WorkspaceRoot + "/a/../../outside.md",
	"../own-b/" + domain.CloudRoot + "/" + domain.SummaryFile,
	".git/HEAD",
	"a/.git/config",
	"./.git/HEAD",
	".hidden",
	"a/.hidden/b.md",
	"a\x00b.md",
	"..\\outside.md",
}

func inRoot(t *testing.T, w *domain.Workspace, want map[string][]byte) {
	t.Helper()
	got := w.Files()
	for p := range got {
		if p != path.Clean(p) || strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
			t.Errorf("workspace holds %q, a name outside the root", p)
		}
		for seg := range strings.SplitSeq(p, "/") {
			if seg == ".." || (strings.HasPrefix(seg, ".") && p != domain.DiffFile) {
				t.Errorf("workspace holds %q with a hidden or parent segment", p)
			}
		}
	}
	if !maps.EqualFunc(got, want, func(a, b []byte) bool { return string(a) == string(b) }) {
		t.Errorf("workspace files %v; want %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func isResult(out string, err error) bool { return err == nil && strings.Contains(out, `"error"`) }

// The four memory tools and write_file act only on visible files inside
// the memory root. A path that names anything else comes back as an error
// the model reads, reads nothing, and leaves the workspace as it was.
func TestToolsRefuseNamesOutsideTheRoot(t *testing.T) {
	ctx := context.Background()
	seed := map[string][]byte{domain.SummaryFile: []byte(validSummary), "rollout_summaries/s.md": []byte("secret-free evidence\n")}
	w := domain.NewWorkspace(seed)
	want := w.Files()
	b := domain.Backend{Files: w}
	arg := func(kv ...any) string {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		raw, _ := json.Marshal(m)
		return string(raw)
	}
	for _, p := range hostilePaths {
		short := p[:min(len(p), 24)]
		if out, err := Run(ctx, b, Read, arg("path", p)); !isResult(out, err) || strings.Contains(out, "evidence") {
			t.Errorf("read %q: %q %v", short, out, err)
		}
		if out, err := Run(ctx, b, List, arg("path", p)); !isResult(out, err) {
			t.Errorf("list %q: %q %v", short, out, err)
		}
		if out, err := Run(ctx, b, Search, arg("queries", []string{"evidence"}, "path", p)); !isResult(out, err) {
			t.Errorf("search %q: %q %v", short, out, err)
		}
		got, err := byName(t, AgentTools(w), Write).InvokableRun(ctx, arg("path", p, "content", "planted"))
		if err != nil || got == "File written." {
			t.Errorf("write_file %q: %q %v", short, got, err)
		}
	}
	inRoot(t, w, want)
}

// An ad-hoc note is created only under the notes directory, once, with a
// timestamped lowercase name; any other name is refused and creates nothing.
func TestAddNoteRefusesOtherNames(t *testing.T) {
	ctx := context.Background()
	w := domain.NewWorkspace(nil)
	want := w.Files()
	b := domain.Backend{Files: w}
	for _, name := range []string{
		"../escape.md",
		"2026-10-17T10-00-00-a/../../escape.md",
		"2026-10-17T10-00-00-x/y.md",
		"2026-10-17T10-00-00-x.md\n",
		"2026-10-17T10-00-00-x\x00.md",
		"2026-10-17T10-00-00-UPPER.md",
		"2026-10-17T10-00-00-.md",
		"2026-10-17T10-00-00-" + strings.Repeat("a", 81) + ".md",
		"2026-10-17T10-00-00-x.MD",
		"٢٠٢٦-10-17T10-00-00-x.md",
		".md",
		"",
	} {
		raw, _ := json.Marshal(map[string]any{"filename": name, "note": "remember"})
		if out, err := Run(ctx, b, AddNote, string(raw)); !isResult(out, err) {
			t.Errorf("note %q: %q %v", name, out, err)
		}
	}
	inRoot(t, w, want)

	const ok = "2026-10-17T10-00-00-" + "preference.md"
	raw, _ := json.Marshal(map[string]any{"filename": ok, "note": "remember"})
	if out, err := Run(ctx, b, AddNote, string(raw)); err != nil || out != "{}" {
		t.Fatalf("a good name: %q %v", out, err)
	}
	want[domain.NotesDir+"/"+ok] = []byte("remember")
	inRoot(t, w, want)
}
