//go:build darwin || linux

package app_test

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

const notRead = "Not executed: file has not been read yet. Read it first before writing to it"

func args(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// Port of TestWriteFile_NotReadYet and TestEditFile_NotReadYet: a blind
// write of an existing file sends nothing; after a Read it lands.
func TestWriteNeedsRead(t *testing.T) {
	for _, c := range []struct {
		name string
		tool string
		args map[string]any
		want string
	}{
		{"write", app.ToolWriteFile, args("file_path", "f.txt", "content", "new\n"), "new\n"},
		{"edit", app.ToolEditFile, args("file_path", "f.txt", "old_string", "old", "new_string", "new"), "new\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSession(t)
			s.put(t, "f.txt", "old\n")
			w := &countingWorld{World: s.world}
			s.world = w
			wantText(t, s.call(t, c.tool, c.args), true, notRead)
			if w.count() != 0 || s.content(t, "f.txt") != "old\n" {
				t.Fatalf("blind %s wrote %d times", c.name, w.count())
			}
			s.call(t, app.ToolReadFile, args("file_path", "f.txt"))
			wantText(t, s.call(t, c.tool, c.args), false, "has been updated")
			if got := s.content(t, "f.txt"); got != c.want {
				t.Fatalf("content = %q", got)
			}
		})
	}
}

// A missing file is created with no witness; the create is a baseline.
func TestCreateNeedsNoRead(t *testing.T) {
	s := newSession(t)
	wantText(t, s.call(t, app.ToolWriteFile, args("file_path", "d/new.txt", "content", "a\n")), false,
		"File created successfully at: d/new.txt"+domain.FileStateCurrent)
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "d/new.txt", "old_string", "a", "new_string", "b")), false, "has been updated")
	if got := s.content(t, "d/new.txt"); got != "b\n" {
		t.Fatalf("content = %q", got)
	}
}

// Port of TestFileReadWitnessSupportsReadEditReadEdit and the chained-edit
// rule: a successful write is a baseline, so edits chain without a reread.
func TestEditsChain(t *testing.T) {
	s := newSession(t)
	s.put(t, "f.txt", "first\nsecond\n")
	s.call(t, app.ToolReadFile, args("file_path", "f.txt", "limit", 1))
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "f.txt", "old_string", "first", "new_string", "FIRST")), false, domain.FileStateCurrent)
	s.call(t, app.ToolReadFile, args("file_path", "f.txt", "limit", 1))
	s.call(t, app.ToolEditFile, args("file_path", "f.txt", "old_string", "FIRST", "new_string", "changed"))
	wantText(t, s.call(t, app.ToolEditFile, args("file_path", "f.txt", "old_string", "second", "new_string", "2")), false, "has been updated")
	if got := s.content(t, "f.txt"); got != "changed\n2\n" {
		t.Fatalf("content = %q", got)
	}
}

// Port of TestEditFile_PartialReadAllowsAllTargets: ranges do not decide
// eligibility (M39), so a partial Read authorises any target.
func TestPartialReadAllowsAllTargets(t *testing.T) {
	for _, all := range []bool{false, true} {
		s := newSession(t)
		s.put(t, "p.txt", "seen\nunseen\nseen\n")
		w := &countingWorld{World: s.world}
		s.world = w
		s.call(t, app.ToolReadFile, args("file_path", "p.txt", "limit", 1))
		old := "unseen"
		if all {
			old = "seen"
		}
		wantText(t, s.call(t, app.ToolEditFile, args("file_path", "p.txt", "old_string", old, "new_string", "changed", "replace_all", all)), false, "updated")
		if w.count() != 1 {
			t.Fatalf("replace_all=%v: %d writes", all, w.count())
		}
	}
}

// Port of TestFileReadWitnessExpiresOnMidRunCompaction in tool form: a
// Read the context no longer holds does not authorise.
func TestForgottenReadDoesNotAuthorise(t *testing.T) {
	s := newSession(t)
	s.put(t, "f.txt", "first\n")
	s.call(t, app.ToolReadFile, args("file_path", "f.txt"))
	s.forget()
	o := s.call(t, app.ToolEditFile, args("file_path", "f.txt", "old_string", "first", "new_string", "FIRST"))
	wantText(t, o, true, notRead)
	if !strings.Contains(text(o), "context compaction") || s.content(t, "f.txt") != "first\n" {
		t.Fatalf("result %q, content %q", text(o), s.content(t, "f.txt"))
	}
}
