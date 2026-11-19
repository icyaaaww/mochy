package domain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// WorkspaceRoot is the absolute path the consolidation agent knows the
// memory root by: the read path's /cloud name of it.
const WorkspaceRoot = "/cloud/" + CloudRoot

// Workspace is one consolidation's copy of the owner's memory root: the
// visible files pulled from it, path to content. A path with a segment
// starting with "." is never in it. It is Files for the agent, whose paths
// may also be absolute within WorkspaceRoot, and is safe for concurrent use
// by the agent's parallel tool calls.
type Workspace struct {
	mu    sync.Mutex
	files map[string][]byte
	dirs  map[string]bool
}

// NewWorkspace is the workspace of the pulled files, with upstream's fixed
// layout; a hidden or unclean path is left out.
func NewWorkspace(pulled map[string][]byte) *Workspace {
	w := &Workspace{files: map[string][]byte{}, dirs: map[string]bool{}}
	for p, b := range pulled {
		if c, err := ScopedPath(p); err == nil && c == p && p != "" {
			w.files[p] = bytes.Clone(b)
			w.addDirs(p)
		}
	}
	for _, d := range []string{"rollout_summaries", NotesDir} {
		w.addDirs(d + "/")
	}
	delete(w.files, DiffFile)
	return w
}

func (w *Workspace) addDirs(p string) {
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		w.dirs[d] = true
	}
}

func (w *Workspace) write(p string, data []byte) error {
	if p == "" || w.dirs[p] {
		return invalidInput("path %q is a directory", p)
	}
	w.files[p] = bytes.Clone(data)
	w.addDirs(p)
	return nil
}

// Files is the workspace's content, path to bytes.
func (w *Workspace) Files() map[string][]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[string][]byte, len(w.files))
	for p, b := range w.files {
		out[p] = bytes.Clone(b)
	}
	return out
}

func (w *Workspace) rel(p string) (string, error) {
	if r, ok := strings.CutPrefix(p, WorkspaceRoot); ok && (r == "" || r[0] == '/') {
		p = strings.TrimPrefix(r, "/")
	}
	return ScopedPath(p)
}

func (w *Workspace) Read(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := w.rel(p)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	b, ok := w.files[p]
	if !ok {
		return nil, fmt.Errorf("read %s: %w", p, fs.ErrNotExist)
	}
	return bytes.Clone(b), nil
}

func (w *Workspace) List(ctx context.Context, p string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := w.rel(p)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.files[p]; ok {
		return []Entry{{p, "file"}}, nil
	}
	if p != "" && !w.dirs[p] {
		return nil, fmt.Errorf("list %s: %w", p, fs.ErrNotExist)
	}
	parent := p
	if parent == "" {
		parent = "."
	}
	out := []Entry{}
	add := func(child, kind string) {
		if path.Dir(child) == parent {
			out = append(out, Entry{child, kind})
		}
	}
	for d := range w.dirs {
		add(d, "directory")
	}
	for f := range w.files {
		add(f, "file")
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func (w *Workspace) Create(ctx context.Context, p string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := w.rel(p)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.files[p]; ok {
		return fmt.Errorf("create %s: %w", p, fs.ErrExist)
	}
	return w.write(p, data)
}

// Write creates or replaces the file at p.
func (w *Workspace) Write(ctx context.Context, p string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := w.rel(p)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.write(p, data)
}

// SyncRollouts writes one rollout summary per output, at most limit, and
// removes every other rollout summary.
func (w *Workspace) SyncRollouts(outputs []Stage1Output, limit int) {
	outputs = outputs[:min(len(outputs), max(limit, 0))]
	keep := map[string]bool{}
	for _, m := range outputs {
		keep["rollout_summaries/"+RolloutFilename(m)] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for p := range w.files {
		if path.Dir(p) == "rollout_summaries" && strings.HasSuffix(p, ".md") && !keep[p] {
			delete(w.files, p)
		}
	}
	for _, m := range outputs {
		body := fmt.Sprintf("thread_id: %s\nupdated_at: %s\nrollout_path: %s\ncwd: %s\n", m.ThreadID,
			time.Unix(m.SourceUpdatedAt, 0).UTC().Format("2006-01-02T15:04:05+00:00"), m.RolloutPath, m.CWD)
		if m.GitBranch != "" {
			body += "git_branch: " + m.GitBranch + "\n"
		}
		p := "rollout_summaries/" + RolloutFilename(m)
		w.files[p] = []byte(body + "\n" + m.Summary + "\n")
		w.addDirs(p)
	}
}

// PruneResources removes an extension's resources named by a time at least
// 14 days before now, for each extension that has instructions.
func (w *Workspace) PruneResources(now time.Time) {
	cutoff := now.Add(-14 * 24 * time.Hour)
	w.mu.Lock()
	defer w.mu.Unlock()
	for p := range w.files {
		parts := strings.Split(p, "/")
		if len(parts) != 4 || parts[0] != "extensions" || parts[2] != "resources" {
			continue
		}
		if _, ok := w.files["extensions/"+parts[1]+"/instructions.md"]; !ok {
			continue
		}
		name := parts[3]
		if len(name) < 19 || !strings.HasSuffix(name, ".md") {
			continue
		}
		if stamp, err := time.Parse("2006-01-02T15-04-05", name[:19]); err == nil && !stamp.After(cutoff) {
			delete(w.files, p)
		}
	}
}

// HasDir reports whether the workspace has a file under the directory rel.
func (w *Workspace) HasDir(rel string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for p := range w.files {
		if strings.HasPrefix(p, rel+"/") {
			return true
		}
	}
	return false
}

// WriteDiff writes the diff file the consolidation prompt reads first.
func (w *Workspace) WriteDiff(d WorkspaceDiff) {
	text := "# Memory Workspace Diff\n\nGenerated by Codex before Phase 2 memory consolidation. Read this file first and do not edit it.\n\n## Status\n"
	if !d.Changed() {
		text += "- none\n"
	} else {
		for line := range strings.SplitSeq(strings.TrimSuffix(d.Status, "\n"), "\n") {
			status, name, _ := strings.Cut(line, "\t")
			text += "- " + status + " " + name + "\n"
		}
		text += "\n## Diff\n\n```diff\n"
		const limit = 4 << 20
		diff := d.Unified
		if len(diff) > limit {
			diff = diff[:floorBoundary(diff, limit)]
			if !strings.HasSuffix(diff, "\n") {
				diff += "\n"
			}
			diff += fmt.Sprintf("\n[workspace diff truncated at %d bytes]\n", limit)
		}
		text += diff
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "```\n"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files[DiffFile] = []byte(text)
}

// RemoveDiff takes the diff file out before the workspace is compared or
// published.
func (w *Workspace) RemoveDiff() {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.files, DiffFile)
}

// ErrInvalidSummary is a consolidation whose summary is not in the format.
var ErrInvalidSummary = errors.New("invalid v2 memory summary")

// Validate checks the summary the consolidation left.
func (w *Workspace) Validate() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	summary, ok := w.files[SummaryFile]
	if !ok {
		return fmt.Errorf("read %s: %w", SummaryFile, fs.ErrNotExist)
	}
	if !ValidSummary(string(summary)) {
		return ErrInvalidSummary
	}
	return nil
}
