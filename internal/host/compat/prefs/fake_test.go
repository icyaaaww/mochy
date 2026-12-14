package prefs

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	captureapp "github.com/mochyai/mochy/internal/capture/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// fake is the three owners over one map of values, counting reads and
// recording writes, plus a hint hub for Watch.
type fake struct {
	mu      sync.Mutex
	prefs   map[kernel.OwnerID]Preferences
	sets    []string
	reads   int
	err     error
	failOn  string // the one write that fails with err; "" is every call
	watches map[kernel.OwnerID][]chan struct{}
}

func newFake() *fake {
	return &fake{prefs: map[kernel.OwnerID]Preferences{}, watches: map[kernel.OwnerID][]chan struct{}{}}
}

func (f *fake) deps(watch bool) *deps {
	d := &deps{clk: wallclock.Clock{}, memory: memoryFake{f}, consent: consentFake{f}, manual: manualFake{f}, tx: f, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if watch {
		d.watch = f.watch
	}
	return d
}

// change applies fn to owner's value under the lock, failing with err.
func (f *fake) change(o kernel.OwnerID, name string, fn func(*Preferences)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil && (f.failOn == "" || f.failOn == name) {
		return f.err
	}
	p := f.prefs[o]
	fn(&p)
	f.prefs[o] = p
	f.sets = append(f.sets, name)
	return nil
}

// InTx is one atomic commit over the values: an error from fn restores
// the values and writes it saw. The owners' fakes ignore the Tx.
func (f *fake) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, _ ...store.TxOption) error {
	f.mu.Lock()
	saved, n := maps.Clone(f.prefs), len(f.sets)
	f.mu.Unlock()
	err := fn(ctx, nil)
	if err != nil {
		f.mu.Lock()
		f.prefs, f.sets = saved, f.sets[:n]
		f.mu.Unlock()
	}
	return err
}

func (f *fake) value(o kernel.OwnerID) (Preferences, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.failOn != "" {
		return f.prefs[o], nil
	}
	return f.prefs[o], f.err
}

func (f *fake) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func (f *fake) setCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sets...)
}

func (f *fake) watch(ctx context.Context, o kernel.OwnerID) <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan struct{}, 1)
	f.watches[o] = append(f.watches[o], ch)
	return ch
}

// hint is an owner's hint; drop closes owner's watches as a lost transport.
func (f *fake) hint(o kernel.OwnerID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ch := range f.watches[o] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (f *fake) drop(o kernel.OwnerID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ch := range f.watches[o] {
		close(ch)
	}
	delete(f.watches, o)
}

type memoryFake struct{ f *fake }

func (m memoryFake) Get(_ context.Context, p kernel.Principal) (memorydomain.MemorySettings, error) {
	v, err := m.f.value(p.Owner)
	s := memorydomain.RestoreSettings(p.Owner, v.MemoryEnabled, "")
	return s, err
}

func (m memoryFake) SetEnabledIn(_ context.Context, _ store.Tx, p kernel.Principal, on bool) (memorydomain.MemorySettings, error) {
	err := m.f.change(p.Owner, "memory", func(v *Preferences) { v.MemoryEnabled = on })
	s := memorydomain.RestoreSettings(p.Owner, on, "")
	return s, err
}

type consentFake struct{ f *fake }

func (c consentFake) Get(_ context.Context, p kernel.Principal) (captureapp.ConsentView, error) {
	v, err := c.f.value(p.Owner)
	return captureapp.ConsentView{On: v.ExperienceImprovementEnabled}, err
}

func (c consentFake) SetIn(_ store.Tx, p kernel.Principal, on bool) (captureapp.ConsentView, error) {
	err := c.f.change(p.Owner, "consent", func(v *Preferences) { v.ExperienceImprovementEnabled = on })
	return captureapp.ConsentView{On: on}, err
}

type manualFake struct{ f *fake }

func (m manualFake) ManualSwitch(_ context.Context, o kernel.OwnerID) (bool, error) {
	v, err := m.f.value(o)
	return v.ManualChannelSwitch, err
}

func (m manualFake) SetManualSwitchIn(_ store.Tx, o kernel.OwnerID, on bool) error {
	return m.f.change(o, "manual", func(v *Preferences) { v.ManualChannelSwitch = on })
}

// router is the routes under a JSON fallback like compat.Handler's.
func router(d *deps) http.Handler {
	mux := http.NewServeMux()
	d.register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		kit.JSON(w, http.StatusNotFound, map[string]string{"code": kit.CodeNotFound})
	})
	return mux
}

func as(r *http.Request, o kernel.OwnerID) *http.Request {
	return r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: o}))
}

func put(t *testing.T, h http.Handler, o kernel.OwnerID, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, as(httptest.NewRequest(http.MethodPut, "/v1/preferences", strings.NewReader(body)), o))
	return rec
}
