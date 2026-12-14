package sse_test

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// view is a ListView and FeedSubscriber over a fixed set of trees; it
// counts every read. Tests change rows and send wakes on sigs.
type view struct {
	mu       sync.Mutex
	owner    kernel.OwnerID
	versions map[kernel.TreeID]kernel.Seq
	rows     []domain.Entry
	reads    int
	sigs     chan app.Signal
}

func newView(o kernel.OwnerID) *view {
	return &view{owner: o, versions: map[kernel.TreeID]kernel.Seq{}, sigs: make(chan app.Signal, 8)}
}

// put stores b in tree t, listed, and bumps t's version.
func (v *view) put(t kernel.TreeID, b kernel.BranchID, title string) {
	v.putAt(t, b, title, time.Time{})
}

func (v *view) putAt(t kernel.TreeID, b kernel.BranchID, title string, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.versions[t]++
	v.rows = slices.DeleteFunc(v.rows, func(e domain.Entry) bool { return e.Branch == b })
	v.rows = append(v.rows, domain.Entry{Owner: v.owner, Tree: t, Branch: b, Title: title, LastActivityAt: at, Listed: true})
}

func (v *view) readCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.reads
}

func (v *view) tree(t kernel.TreeID) domain.TreeView {
	tv := domain.TreeView{Tree: t, Version: v.versions[t], Items: []domain.ListItem{}}
	for _, e := range v.rows {
		if e.Tree == t {
			tv.Items = append(tv.Items, domain.NewListItem(e, domain.NewReadReceipt(v.owner, e.Branch)))
		}
	}
	return tv
}

func (v *view) All(context.Context, kernel.OwnerID) (domain.Snapshot, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reads++
	var s domain.Snapshot
	for _, t := range slices.Sorted(maps.Keys(v.versions)) {
		s.Trees = append(s.Trees, v.tree(t))
	}
	return s, nil
}

func (v *view) Page(_ context.Context, _ kernel.OwnerID, after *domain.TreeCursor, limit int) (domain.Snapshot, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reads++
	if limit <= 0 {
		return domain.Snapshot{}, nil
	}
	type keyed struct {
		tv domain.TreeView
		k  domain.TreeCursor
	}
	var all []keyed
	for _, t := range slices.Sorted(maps.Keys(v.versions)) {
		tv := v.tree(t)
		if len(tv.Items) == 0 {
			continue
		}
		k := treeKeyOf(tv)
		if after != nil && compareTreeCursors(k, *after) <= 0 {
			continue
		}
		all = append(all, keyed{tv: tv, k: k})
	}
	slices.SortFunc(all, func(a, b keyed) int { return compareTreeCursors(a.k, b.k) })
	var next *domain.TreeCursor
	if len(all) > limit {
		c := all[limit-1].k
		next = &c
		all = all[:limit]
	}
	out := make([]domain.TreeView, len(all))
	for i, a := range all {
		out[i] = a.tv
	}
	return domain.Snapshot{Trees: out, NextCursor: next}, nil
}

func treeKeyOf(v domain.TreeView) domain.TreeCursor {
	k := domain.TreeCursor{Tree: v.Tree}
	for i, it := range v.Items {
		if it.Pinned {
			k.Pinned = true
		}
		at := it.LastActivityAt.UTC()
		if i == 0 || at.After(k.LastActivityAt) {
			k.LastActivityAt = at
		}
	}
	return k
}

func compareTreeCursors(a, b domain.TreeCursor) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	if !a.LastActivityAt.Equal(b.LastActivityAt) {
		if a.LastActivityAt.After(b.LastActivityAt) {
			return -1
		}
		return 1
	}
	return cmp.Compare(b.Tree, a.Tree)
}

func (v *view) Trees(_ context.Context, _ kernel.OwnerID, ts []kernel.TreeID) ([]domain.TreeView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reads++
	var out []domain.TreeView
	for _, t := range ts {
		if _, ok := v.versions[t]; ok {
			out = append(out, v.tree(t))
		}
	}
	return out, nil
}

func (v *view) Stamps(context.Context, kernel.OwnerID) ([]domain.TreeStamp, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reads++
	var out []domain.TreeStamp
	for t, n := range v.versions {
		out = append(out, domain.TreeStamp{Tree: t, Version: n})
	}
	return out, nil
}

func (v *view) Search(context.Context, kernel.OwnerID, string, int) ([]domain.ListItem, error) {
	return nil, nil
}

func (v *view) Subscribe(context.Context, kernel.OwnerID) <-chan app.Signal { return v.sigs }

// recorder keeps every Write as one frame.
type recorder struct {
	mu      sync.Mutex
	header  http.Header
	code    int
	flushes int
	flushed chan struct{}
	frames  []string
	// stalled makes every write deadline fail, as on a connection whose
	// client stopped reading.
	stalled bool
}

func newRecorder() *recorder {
	return &recorder{header: http.Header{}, flushed: make(chan struct{}, 1)}
}

func (r *recorder) Header() http.Header  { return r.header }
func (r *recorder) WriteHeader(code int) { r.code = code }
func (r *recorder) Flush() {
	r.mu.Lock()
	r.flushes++
	r.mu.Unlock()
	select {
	case r.flushed <- struct{}{}:
	default:
	}
}
func (r *recorder) SetWriteDeadline(t time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stalled {
		return os.ErrDeadlineExceeded
	}
	return nil
}

func (r *recorder) stall() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stalled = true
}

func (r *recorder) flushCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushes
}

func (r *recorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, string(b))
	return len(b), nil
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.frames)
}

// events are the frames that are not keepalives.
func (r *recorder) events() []string {
	return slices.DeleteFunc(r.snapshot(), func(f string) bool { return strings.HasPrefix(f, ":") })
}

// realClock is the wall clock (synctest's inside a bubble); tests of this
// layer may not import kernel/wallclock.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) NewTimer(d time.Duration) kernel.Timer { return timer{time.NewTimer(d)} }

type timer struct{ t *time.Timer }

func (t timer) C() <-chan time.Time { return t.t.C }
func (t timer) Stop() bool          { return t.t.Stop() }
