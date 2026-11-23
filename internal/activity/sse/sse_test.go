package sse_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/sse"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

var alice = kernel.Principal{Owner: "alice"}

// open serves the stream for w into rec until ctx ends; done closes when
// the handler returns.
func open(ctx context.Context, w sse.Watcher, rec *recorder) (done chan struct{}) {
	mux := http.NewServeMux()
	sse.Register(mux, w)
	r := httptest.NewRequest("GET", "/activity/stream", nil).WithContext(identity.WithPrincipal(ctx, alice))
	done = make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(rec, r)
	}()
	return done
}

// parse splits an event frame into its name and data.
func parse(t *testing.T, frame string) (string, map[string]any) {
	t.Helper()
	var name, data string
	for line := range strings.SplitSeq(strings.TrimSpace(frame), "\n") {
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			name = v
		}
		if v, ok := strings.CutPrefix(line, "data: "); ok {
			data = v
		}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		t.Fatalf("frame %q: %v", frame, err)
	}
	return name, m
}

// TestStreamSnapshotThenTrees (row 14): the first frame is the snapshot;
// a change to one of two trees is a trees frame of that tree alone, whole.
// Events carry no id.
func TestStreamSnapshotThenTrees(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newView("alice")
		v.put("t1", "a", "A")
		v.put("t2", "b", "B")
		rec := newRecorder()
		ctx, cancel := context.WithCancel(t.Context())
		done := open(ctx, app.NewFollowFeed(v, v, realClock{}, app.DefaultCoalesce), rec)
		synctest.Wait()
		v.put("t2", "b", "B2")
		v.sigs <- app.Signal{Kind: app.SignalChanged, Trees: []kernel.TreeID{"t2"}}
		time.Sleep(time.Second)
		synctest.Wait()
		ev := rec.events()
		if len(ev) != 3 || rec.code != http.StatusOK || rec.header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("code %d events %q", rec.code, ev)
		}
		name, snap := parse(t, ev[0])
		if trees := snap["trees"].(map[string]any); name != sse.EventSnapshot || len(trees) != 2 || strings.HasPrefix(ev[0], "id:") {
			t.Fatalf("first frame %q", ev[0])
		}
		if name, p := parse(t, ev[1]); name != sse.EventPref || p["topic"] != app.PrefTopicAll {
			t.Fatalf("second frame %q", ev[1])
		}
		name, d := parse(t, ev[2])
		trees := d["trees"].(map[string]any)
		t2, ok := trees["t2"].(map[string]any)
		if name != sse.EventTrees || len(trees) != 1 || !ok || t2["version"] != float64(2) || len(t2["branches"].([]any)) != 1 {
			t.Fatalf("trees frame %q", ev[2])
		}
		cancel()
		<-done
	})
}

// TestKeepaliveNeverReadsTheStore (row 13): an idle hour is 1800
// keepalives and no store read after the first snapshot.
func TestKeepaliveNeverReadsTheStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newView("alice")
		v.put("t1", "a", "A")
		rec := newRecorder()
		ctx, cancel := context.WithCancel(t.Context())
		done := open(ctx, app.NewFollowFeed(v, v, realClock{}, app.DefaultCoalesce), rec)
		synctest.Wait()
		reads := v.readCount()
		time.Sleep(time.Hour)
		synctest.Wait()
		n := len(rec.snapshot()) - len(rec.events())
		if n != int(time.Hour/sse.Keepalive) || v.readCount() != reads {
			t.Fatalf("keepalives %d (want %d), reads %d -> %d", n, time.Hour/sse.Keepalive, reads, v.readCount())
		}
		cancel()
		<-done
	})
}

// No subscription is 503; a feed that closes ends the response, so the
// client reconnects.
func TestStreamUnavailableAndClosed(t *testing.T) {
	rec := newRecorder()
	<-open(t.Context(), nil, rec)
	if rec.code != http.StatusServiceUnavailable {
		t.Fatalf("no watcher: %d", rec.code)
	}
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()
		done := open(t.Context(), closing{}, rec)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("handler still running after the feed closed")
		}
	})
}

type closing struct{}

func (closing) Watch(context.Context, kernel.Principal) <-chan app.Frame {
	ch := make(chan app.Frame)
	close(ch)
	return ch
}

type blockingWatcher struct {
	entered chan struct{}
	release chan struct{}
}

func (b blockingWatcher) Watch(ctx context.Context, _ kernel.Principal) <-chan app.Frame {
	close(b.entered)
	ch := make(chan app.Frame)
	go func() {
		defer close(ch)
		select {
		case <-b.release:
		case <-ctx.Done():
		}
	}()
	return ch
}

// Headers are flushed immediately after WriteHeader(200), before the watcher
// finishes its initial snapshot query.
func TestStreamFlushesHeadersBeforeSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()
		w := blockingWatcher{entered: make(chan struct{}), release: make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		done := open(ctx, w, rec)
		<-w.entered
		if rec.code != http.StatusOK || rec.header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("headers not written before Watch: code=%d ct=%q", rec.code, rec.header.Get("Content-Type"))
		}
		if rec.flushCount() < 1 {
			t.Fatalf("headers not flushed before Watch: flushes=%d", rec.flushCount())
		}
		if len(rec.snapshot()) != 0 {
			t.Fatalf("unexpected frames before snapshot: %q", rec.snapshot())
		}
		close(w.release)
		cancel()
		<-done
	})
}
