package blobtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"testing"

	"github.com/mochyai/mochy/internal/blob"
)

// failingReader yields half of b, then calls fail and returns its error.
type failingReader struct {
	b    []byte
	sent bool
	fail func() error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.b[:len(r.b)/2]), nil
	}
	return 0, r.fail()
}

func testAtomicVisibility(t *testing.T, s Subject) {
	b := payload(256<<10, 6)
	errReader := errors.New("reader broke")
	t.Run("cancel mid-write", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &failingReader{b: b, fail: func() error { cancel(); return ctx.Err() }}
		if _, err := s.Store.Put(ctx, "av/cancel", r, declare(b, "text/plain")); err == nil {
			t.Fatal("Put with a cancelled write succeeded")
		}
		wantAbsent(t, s.Store, "av/cancel")
	})
	t.Run("reader error", func(t *testing.T) {
		r := &failingReader{b: b, fail: func() error { return errReader }}
		if _, err := s.Store.Put(context.Background(), "av/broken", r, declare(b, "text/plain")); err == nil {
			t.Fatal("Put with a failing reader succeeded")
		}
		wantAbsent(t, s.Store, "av/broken")
	})
	t.Run("cancelled before send", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := s.Store.Put(ctx, "av/early", bytes.NewReader(b), declare(b, "text/plain"))
		wantErr(t, "Put with cancelled ctx", err, context.Canceled)
		wantAbsent(t, s.Store, "av/early")
	})
	t.Run("nothing listed", func(t *testing.T) {
		if got := list(t, s.Store, ""); len(got) != 0 {
			t.Fatalf("List after failed writes = %v, want empty", got)
		}
	})
}

func testDeleteWhileReading(t *testing.T, s Subject) {
	ctx := context.Background()
	b := payload(1<<20, 7)
	mustPut(t, s.Store, "dwr/obj", b, "text/plain")
	rc, _, err := s.Store.Get(ctx, "dwr/obj", blob.Whole)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()
	head := make([]byte, 1<<10)
	if _, err := io.ReadFull(rc, head); err != nil {
		t.Fatalf("read head: %v", err)
	}
	if err := s.Store.Delete(ctx, "dwr/obj"); err != nil {
		t.Fatalf("Delete while reading: %v", err)
	}
	wantAbsent(t, s.Store, "dwr/obj")
	rest, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read after Delete: %v", err)
	}
	if !bytes.Equal(append(head, rest...), b) {
		t.Fatal("reader opened before Delete did not see the full object")
	}
}

func testRange(t *testing.T, s Subject) {
	b := payload(100, 8)
	mustPut(t, s.Store, "range/obj", b, "text/plain")
	mustPut(t, s.Store, "range/empty", nil, "text/plain")
	tests := []struct {
		name string
		key  string
		opts blob.GetOpts
		want []byte
		bad  bool
	}{
		{"whole", "range/obj", blob.Whole, b, false},
		{"head", "range/obj", blob.GetOpts{Offset: 0, Length: 10}, b[:10], false},
		{"middle", "range/obj", blob.GetOpts{Offset: 40, Length: 20}, b[40:60], false},
		{"tail exact", "range/obj", blob.GetOpts{Offset: 90, Length: 10}, b[90:], false},
		{"to end", "range/obj", blob.GetOpts{Offset: 37, Length: -1}, b[37:], false},
		{"zero length", "range/obj", blob.GetOpts{Offset: 5, Length: 0}, nil, false},
		{"offset at end", "range/obj", blob.GetOpts{Offset: 100, Length: -1}, nil, false},
		{"empty object", "range/empty", blob.Whole, nil, false},
		{"offset past end", "range/obj", blob.GetOpts{Offset: 101, Length: -1}, nil, true},
		{"length past end", "range/obj", blob.GetOpts{Offset: 95, Length: 6}, nil, true},
		{"negative offset", "range/obj", blob.GetOpts{Offset: -1, Length: 1}, nil, true},
		{"past end of empty", "range/empty", blob.GetOpts{Offset: 1, Length: -1}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.bad {
				rc, _, err := s.Store.Get(context.Background(), tt.key, tt.opts)
				if err == nil {
					rc.Close()
				}
				wantErr(t, "Get", err, blob.ErrInvalidRange)
				return
			}
			got, info := mustRead(t, s.Store, tt.key, tt.opts)
			if !bytes.Equal(got, tt.want) {
				t.Fatalf("Get %+v returned %d bytes, want %d matching", tt.opts, len(got), len(tt.want))
			}
			if tt.key == "range/obj" && (info.Size != 100 || info.SHA256 != digest(b)) {
				t.Fatalf("range Info = %+v, want the whole object's", info)
			}
		})
	}
}

func testList(t *testing.T, s Subject) {
	ctx := context.Background()
	objs := map[string]int{"ls/a": 3, "ls/b/c": 5, "lt/x": 7, "pa/x": 1, "pab/y": 2}
	for k, n := range objs {
		mustPut(t, s.Store, k, payload(n, 9), "text/plain")
	}
	check := func(prefix string, want map[string]int64) {
		t.Helper()
		if got := list(t, s.Store, prefix); !maps.Equal(got, want) {
			t.Fatalf("List(%q) = %v, want %v", prefix, got, want)
		}
	}
	check("ls/", map[string]int64{"ls/a": 3, "ls/b/c": 5})
	check("ls/b/", map[string]int64{"ls/b/c": 5})
	check("pa", map[string]int64{"pa/x": 1, "pab/y": 2})
	check("none/", map[string]int64{})
	check("", map[string]int64{"ls/a": 3, "ls/b/c": 5, "lt/x": 7, "pa/x": 1, "pab/y": 2})
	if err := s.Store.Delete(ctx, "ls/a"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	check("ls/", map[string]int64{"ls/b/c": 5})
	for _, err := range s.Store.List(ctx, "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		break // stopping early must be safe
	}
}

func list(t *testing.T, st blob.Store, prefix string) map[string]int64 {
	t.Helper()
	got := map[string]int64{}
	for e, err := range st.List(context.Background(), prefix) {
		if err != nil {
			t.Fatalf("List(%q): %v", prefix, err)
		}
		got[e.Key] = e.Size
	}
	return got
}
