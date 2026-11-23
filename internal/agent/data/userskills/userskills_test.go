package userskills

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

type fakeFile struct {
	token filesdomain.EntryToken
	body  string
}

type fakeSpace struct {
	mu    sync.RWMutex
	files map[kernel.OwnerID]map[string]fakeFile
	reads atomic.Int64
}

func newFakeSpace() *fakeSpace {
	return &fakeSpace{files: make(map[kernel.OwnerID]map[string]fakeFile)}
}

func (f *fakeSpace) put(owner kernel.OwnerID, relPath string, tok filesdomain.EntryToken, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files[owner] == nil {
		f.files[owner] = make(map[string]fakeFile)
	}
	f.files[owner][relPath] = fakeFile{token: tok, body: body}
}

func (f *fakeSpace) del(owner kernel.OwnerID, relPath string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files[owner], relPath)
}

func (f *fakeSpace) skills(cap int) *Skills {
	return &Skills{
		listFn: func(_ context.Context, a filesdomain.Actor, _ filesdomain.Path, _ string, _ int) (filesapp.Listing, error) {
			f.mu.RLock()
			defer f.mu.RUnlock()
			var paths []string
			for p := range f.files[a.Owner] {
				paths = append(paths, p)
			}
			slices.Sort(paths)
			var entries []filesdomain.EntryView
			for _, raw := range paths {
				p, err := filesdomain.ParsePath(raw)
				if err != nil {
					return filesapp.Listing{}, err
				}
				entries = append(entries, filesdomain.EntryView{
					Owner: a.Owner,
					Path:  p,
					Token: f.files[a.Owner][raw].token,
				})
			}
			return filesapp.Listing{Entries: entries}, nil
		},
		readFn: func(_ context.Context, a filesdomain.Actor, p filesdomain.Path, _, _ int64) (filesdomain.EntryView, io.ReadCloser, error) {
			f.reads.Add(1)
			f.mu.RLock()
			ff, ok := f.files[a.Owner][p.String()]
			f.mu.RUnlock()
			if !ok {
				return filesdomain.EntryView{}, nil, filesdomain.ErrNotFound
			}
			ev := filesdomain.EntryView{Owner: a.Owner, Path: p, Token: ff.token}
			return ev, io.NopCloser(strings.NewReader(ff.body)), nil
		},
		cache:    make(map[cacheKey]cachedManifest),
		cacheCap: cap,
	}
}

func skillMD(name, desc, body string) string {
	return fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s", name, desc, body)
}

func TestTokenCacheZeroBlobReadsAndRefreshOnNewToken(t *testing.T) {
	ctx := t.Context()
	fs := newFakeSpace()
	fs.put("alice", ".agents/skills/pdf/SKILL.md", "tok-pdf-1", skillMD("pdf", "PDF v1", "body v1"))
	fs.put("alice", ".agents/skills/pdf/scripts/run.sh", "tok-res-1", "echo hi")
	fs.put("alice", ".agents/skills/sql/SKILL.md", "tok-sql-1", skillMD("sql", "SQL v1", "sql body"))
	fs.put("alice", ".agents/skills/empty/scripts/only.sh", "tok-empty-1", "no manifest")
	fs.put("bob", ".agents/skills/pdf/SKILL.md", "tok-pdf-1", skillMD("pdf", "Bob PDF", "bob body"))

	u := fs.skills(defaultCacheCap)

	// First List reads each existing SKILL.md once (skips empty/ with no SKILL.md).
	got, err := u.List(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 2 {
		t.Fatalf("initial reads = %d, want 2", fs.reads.Load())
	}
	if len(got) != 2 || got[0].Name != "pdf" || got[0].Parsed == nil || got[0].Parsed.Description != "PDF v1" ||
		got[0].BasePath != toolsdomain.FilesScheme+".agents/skills/pdf" || !reflect.DeepEqual(got[0].Resources, []string{"scripts/run.sh"}) {
		t.Fatalf("first List = %+v", got)
	}

	// Second List with unchanged EntryView.Tokens performs 0 ReadEntry/blob reads.
	got2, err := u.List(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 2 {
		t.Fatalf("unchanged second List reads = %d, want 2 (0 new reads)", fs.reads.Load())
	}
	if len(got2) != 2 || got2[0].Parsed.Description != "PDF v1" || got2[1].Parsed.Description != "SQL v1" {
		t.Fatalf("second List = %+v", got2)
	}

	// Overwrite pdf with a new Token: only pdf is re-read (1 new read), sql stays cached.
	fs.put("alice", ".agents/skills/pdf/SKILL.md", "tok-pdf-2", skillMD("pdf", "PDF v2", "body v2"))
	got3, err := u.List(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 3 {
		t.Fatalf("after overwrite reads = %d, want 3 (1 new read)", fs.reads.Load())
	}
	if got3[0].Parsed == nil || got3[0].Parsed.Description != "PDF v2" || got3[0].Parsed.Body != "body v2" {
		t.Fatalf("updated pdf = %+v", got3[0].Parsed)
	}

	// Subsequent List does 0 new reads again.
	if _, err := u.List(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 3 {
		t.Fatalf("unchanged third List reads = %d, want 3", fs.reads.Load())
	}

	// Another owner with the same synthetic token string is isolated and reads its own content.
	bobList, err := u.List(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 4 || len(bobList) != 1 || bobList[0].Parsed.Description != "Bob PDF" {
		t.Fatalf("bob List = %+v, reads = %d", bobList, fs.reads.Load())
	}
}

func TestCacheBoundedEvictionAndSpecialCases(t *testing.T) {
	ctx := t.Context()
	fs := newFakeSpace()
	fs.put("alice", ".agents/skills/s1/SKILL.md", "t1", skillMD("s1", "d1", "b1"))
	fs.put("alice", ".agents/skills/s2/SKILL.md", "t2", skillMD("s2", "d2", "b2"))
	fs.put("alice", ".agents/skills/s3/SKILL.md", "t3", skillMD("s3", "d3", "b3"))

	u := fs.skills(2) // capacity 2 -> s1 evicted when s3 is cached
	if _, err := u.List(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 3 {
		t.Fatalf("initial reads = %d, want 3", fs.reads.Load())
	}
	u.mu.RLock()
	size := len(u.cache)
	u.mu.RUnlock()
	if size != 2 {
		t.Fatalf("cache len = %d, want bounded at 2", size)
	}
	// s2 and s3 stayed cached (0 new reads when listing only them).
	fs.del("alice", ".agents/skills/s1/SKILL.md")
	if _, err := u.List(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 3 {
		t.Fatalf("cached s2+s3 reads = %d, want 3 (0 new reads)", fs.reads.Load())
	}
	// Re-introducing s1 with its original token t1 forces a re-read because t1 was evicted.
	fs.put("alice", ".agents/skills/s1/SKILL.md", "t1", skillMD("s1", "d1", "b1"))
	fs.del("alice", ".agents/skills/s2/SKILL.md")
	fs.del("alice", ".agents/skills/s3/SKILL.md")
	if _, err := u.List(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if fs.reads.Load() != 4 {
		t.Fatalf("evicted s1 reads = %d, want 4 (1 new read)", fs.reads.Load())
	}

	// Fallback directory name and later-directory collision override.
	fs2 := newFakeSpace()
	fs2.put("alice", ".agents/skills/plain/SKILL.md", "tp", "not front matter")
	fs2.put("alice", ".agents/skills/d1/SKILL.md", "td1", skillMD("dup", "first", "b1"))
	fs2.put("alice", ".agents/skills/d2/SKILL.md", "td2", skillMD("dup", "second", "b2"))
	u2 := fs2.skills(16)
	got, err := u2.List(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[agentdomain.SkillName]agentapp.SkillFile{}
	for _, f := range got {
		byName[f.Name] = f
	}
	if len(got) != 2 || byName["plain"].Parsed != nil || byName["dup"].Parsed == nil || byName["dup"].Parsed.Description != "second" {
		t.Fatalf("special cases = %+v", got)
	}
}

func TestTokenCacheConcurrent(t *testing.T) {
	ctx := t.Context()
	fs := newFakeSpace()
	fs.put("alice", ".agents/skills/a/SKILL.md", "ta1", skillMD("a", "alpha", "body"))
	fs.put("alice", ".agents/skills/b/SKILL.md", "tb1", skillMD("b", "beta", "body"))
	u := fs.skills(8)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if _, err := u.List(ctx, "alice"); err != nil {
					t.Errorf("List: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
