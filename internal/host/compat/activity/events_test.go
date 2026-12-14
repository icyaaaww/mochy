package activity

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

type quietFeed struct{ frames <-chan actapp.Frame }

func (f quietFeed) Watch(context.Context, kernel.Principal) <-chan actapp.Frame { return f.frames }

func TestActivityKeepaliveCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := make(chan actapp.Frame, 1)
		fake := newFake()
		frames <- actapp.Frame{Snapshot: &fake.list}
		d := fake.deps()
		d.feed = quietFeed{frames}
		ctx, cancel := context.WithCancel(t.Context())
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(identity.WithPrincipal(ctx, kernel.Principal{Owner: me}), "GET", "/v1/sessions/activity/events", nil)
		done := make(chan struct{})
		go func() { defer close(done); d.events(rec, req) }()
		synctest.Wait()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		cancel()
		<-done
		body := rec.Body.String()
		if n := strings.Count(body, ": keepalive\n\n"); n != 15 {
			t.Fatalf("keepalives %d, want 15", n)
		}
		if n := strings.Count(body, "data: "); n != 1 {
			t.Fatalf("data frames %d, want initial snapshot only", n)
		}
		if strings.Index(body, "data: ") > strings.Index(body, ": keepalive") {
			t.Fatal("keepalive preceded the snapshot")
		}
		before := body
		time.Sleep(3 * httpkit.Keepalive)
		if rec.Body.String() != before {
			t.Fatal("activity wrote after returning")
		}
	})
}
