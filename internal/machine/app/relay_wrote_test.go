//go:build darwin || linux || windows

package app_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/testkit"
)

// Protocol 1.4 daemons emit an empty progress chunk once the request body is
// written, signalling RelayCall.Wrote(true) before RelayHead arrives on both
// local in-memory streams and cross-process SQL body-log replay; protocol 1.3
// daemons immediately signal RelayCall.Wrote(false) on start so callers fall
// back to single-stage timing without fabricating WroteAt.
func TestRelayProto14WroteProgress(t *testing.T) {
	with14 := func(cfg *app.Config) {
		cfg.Supported = domain.SupportedThrough(domain.ProtoRelayWrote)
	}

	t.Run("proto 1.4 local and cross-process body-log replay signal Wrote(true) before head", func(t *testing.T) {
		for _, crossProc := range []bool{false, true} {
			name := "local"
			if crossProc {
				name = "cross-process"
			}
			t.Run(name, func(t *testing.T) {
				onEngines(t, func(t *testing.T, w *world) {
					releaseHead := make(chan struct{})
					var releaseOnce sync.Once
					release := func() { releaseOnce.Do(func() { close(releaseHead) }) }
					up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						_, _ = io.ReadAll(r.Body)
						<-releaseHead
						w.Header().Set("Content-Type", "text/plain")
						_, _ = io.WriteString(w, "hello-1.4")
					}))
					t.Cleanup(up.Close)
					t.Cleanup(release)

					a := w.service("pa", with14)
					caller := a
					if crossProc {
						caller = w.service("pb", with14)
					}
					id := w.local(a)
					dialDaemonVersion(t, w, a, newExecutor(t), id, allCaps, proto.Version{Major: 1, Minor: 4})
					holdRelayCaller(w)

					wroteCh := make(chan bool, 1)
					type result struct {
						r   *app.Relayed
						err error
					}
					done := make(chan result, 1)
					go func() {
						req := relayTo(id, http.MethodPost, up.URL+"/v1", "payload")
						req.Wrote = wroteCh
						r, err := caller.Relay(context.Background(), req)
						done <- result{r, err}
					}()

					select {
					case observed := <-wroteCh:
						if !observed {
							t.Fatal("proto 1.4 signalled Wrote(false), want true")
						}
					case <-time.After(testkit.Patience):
						t.Fatal("RelayCall.Wrote did not signal before RelayHead")
					}
					release()
					res := <-done
					if res.err != nil {
						t.Fatal(res.err)
					}
					if res.r.WroteMs == nil || res.r.HeadMs == nil {
						t.Fatalf("expected relay timing diagnostics on proto 1.4, got %+v", res.r)
					}
					body, err := readRelayed(res.r)
					if err != nil || body != "hello-1.4" {
						t.Fatalf("body=%q err=%v", body, err)
					}
				})
			})
		}
	})

	t.Run("proto 1.3 signals Wrote(false) immediately before head for single-stage fallback", func(t *testing.T) {
		onEngines(t, func(t *testing.T, w *world) {
			releaseHead := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseHead) }) }
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				<-releaseHead
				_, _ = io.WriteString(w, "hello-1.3")
			}))
			t.Cleanup(up.Close)
			t.Cleanup(release)

			a := w.service("pa", with14)
			id := w.local(a)
			dialDaemonVersion(t, w, a, newExecutor(t), id, allCaps, proto.Version{Major: 1, Minor: 3})
			holdRelayCaller(w)

			wroteCh := make(chan bool, 1)
			type result struct {
				r   *app.Relayed
				err error
			}
			done := make(chan result, 1)
			go func() {
				req := relayTo(id, http.MethodPost, up.URL+"/v1", "payload")
				req.Wrote = wroteCh
				r, err := a.Relay(context.Background(), req)
				done <- result{r, err}
			}()

			select {
			case observed := <-wroteCh:
				if observed {
					t.Fatal("proto 1.3 signalled Wrote(true), want false")
				}
			case <-time.After(testkit.Patience):
				t.Fatal("proto 1.3 did not signal unobserved fallback before RelayHead")
			}
			release()
			res := <-done
			if res.err != nil {
				t.Fatal(res.err)
			}
			body, err := readRelayed(res.r)
			if err != nil || body != "hello-1.3" {
				t.Fatalf("body=%q err=%v", body, err)
			}
		})
	})

	t.Run("rolling version change across grace reconnect uses dispatching daemon version", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			before    proto.Version
			after     proto.Version
			wantWrote bool
			wantBody  string
		}{
			{
				name:      "downgrade 1.4 to 1.3 emits Wrote(false) at dispatch",
				before:    proto.Version{Major: 1, Minor: 4},
				after:     proto.Version{Major: 1, Minor: 3},
				wantWrote: false,
				wantBody:  "reconnected-1.3",
			},
			{
				name:      "upgrade 1.3 to 1.4 skips false fallback and emits Wrote(true) on write",
				before:    proto.Version{Major: 1, Minor: 3},
				after:     proto.Version{Major: 1, Minor: 4},
				wantWrote: true,
				wantBody:  "reconnected-1.4",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				onEngines(t, func(t *testing.T, w *world) {
					releaseHead := make(chan struct{})
					var releaseOnce sync.Once
					release := func() { releaseOnce.Do(func() { close(releaseHead) }) }
					up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
						_, _ = io.ReadAll(r.Body)
						<-releaseHead
						_, _ = io.WriteString(rw, tc.wantBody)
					}))
					t.Cleanup(up.Close)
					t.Cleanup(release)

					a := w.service("pa", with14)
					id := w.local(a)
					c := dialDaemonVersion(t, w, a, newExecutor(t), id, allCaps, tc.before)
					holdRelayCaller(w)
					c.stop()
					if err := a.Disconnect(context.Background(), id, c.epoch); err != nil {
						t.Fatal(err)
					}

					wroteCh := make(chan bool, 1)
					type result struct {
						r   *app.Relayed
						err error
					}
					done := make(chan result, 1)
					go func() {
						req := relayTo(id, http.MethodPost, up.URL+"/v1", "payload")
						req.Wrote = wroteCh
						r, err := a.Relay(context.Background(), req)
						done <- result{r, err}
					}()

					testkit.Eventually(t, "queued grace call", testkit.Patience, func() bool {
						calls, err := w.reader().ListCalls(t.Context(), app.CallFilter{Machine: id, States: []domain.CallState{domain.CallQueuedState}})
						return err == nil && len(calls) == 1
					})
					// Must not pre-signal unobserved fallback while still queued before reconnect.
					select {
					case v := <-wroteCh:
						t.Fatalf("wroteCh signalled %v prematurely while call was still queued", v)
					default:
					}

					dialDaemonVersion(t, w, a, newExecutor(t), id, allCaps, tc.after)
					select {
					case observed := <-wroteCh:
						if observed != tc.wantWrote {
							t.Fatalf("wroteCh = %v, want %v", observed, tc.wantWrote)
						}
					case <-time.After(testkit.Patience):
						t.Fatalf("wroteCh did not signal %v after dispatch on %+v", tc.wantWrote, tc.after)
					}
					release()
					res := <-done
					if res.err != nil {
						t.Fatal(res.err)
					}
					body, err := readRelayed(res.r)
					if err != nil || body != tc.wantBody {
						t.Fatalf("body=%q err=%v, want %q", body, err, tc.wantBody)
					}
				})
			})
		}
	})
}
