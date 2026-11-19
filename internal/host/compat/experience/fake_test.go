package experience

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	captureapp "github.com/mochyai/mochy/internal/capture/app"
	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

type storedTurn struct {
	capture domain.Capture
	events  []domain.Event
}

// fakeStore keeps what the use cases wrote and counts every read.
type fakeStore struct {
	mu       sync.Mutex
	puts     []storedTurn
	queries  []domain.CaptureQuery
	rows     []domain.Capture
	next     *domain.CaptureCursor
	bundles  map[string][]byte
	annotate map[string]string
	putErr   error
	reads    atomic.Int32
}

func (s *fakeStore) Put(_ context.Context, c domain.Capture, events []domain.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putErr != nil {
		return s.putErr
	}
	s.puts = append(s.puts, storedTurn{c, slices.Clone(events)})
	return nil
}

func (s *fakeStore) List(_ context.Context, q domain.CaptureQuery) ([]domain.Capture, *domain.CaptureCursor, error) {
	s.reads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	return s.rows, s.next, nil
}

func (s *fakeStore) Bundle(_ context.Context, id string) (io.ReadCloser, error) {
	s.reads.Add(1)
	raw, ok := s.bundles[id]
	if !ok {
		return nil, domain.ErrCaptureNotFound
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (s *fakeStore) Annotate(_ context.Context, id, name, notes string, regression bool) error {
	s.reads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.annotate[id]; !ok {
		return domain.ErrCaptureNotFound
	}
	s.annotate[id] = fmt.Sprint(name, "|", notes, "|", regression)
	return nil
}

func (s *fakeStore) Sweep(context.Context, time.Time) error { return nil }

func (s *fakeStore) only(t *testing.T) storedTurn {
	t.Helper()
	if len(s.puts) != 1 {
		t.Fatalf("%d puts, want 1", len(s.puts))
	}
	return s.puts[0]
}

// fixedConsent is a ledger switched on and off at the given times, or a
// read that fails with err.
type fixedConsent struct {
	switches []time.Time
	err      error
}

func (c fixedConsent) Get(_ context.Context, o kernel.OwnerID) (domain.ConsentLedger, captureapp.Version, error) {
	l := domain.NewConsentLedger(o)
	for i, at := range c.switches {
		if i%2 == 0 {
			l.OptIn(at)
		} else {
			l.OptOut(at)
		}
	}
	return l, 1, c.err
}

func (fixedConsent) Save(context.Context, domain.ConsentLedger, captureapp.Version, []domain.ConsentEvent) error {
	panic("an upload never writes consent")
}

// trees is conversation's tree owner read over a map of tree owners;
// owned, when true, owns every tree for alice. gets records the reads.
type trees struct {
	owned bool
	mine  map[string]bool
	err   error
	gets  []string
}

func (f *trees) TreeOwner(_ context.Context, id kernel.TreeID) (kernel.OwnerID, error) {
	f.gets = append(f.gets, string(id))
	if f.err != nil {
		return "", f.err
	}
	if f.owned || f.mine[string(id)] {
		return "alice", nil
	}
	return "bob", nil
}

var consentStart = time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)

// optedInThenOut: on for one hour starting at consentStart, then off.
var optedInThenOut = fixedConsent{switches: []time.Time{consentStart, consentStart.Add(time.Hour)}}

// keepForever keeps the fixed fixture dates inside retention.
const keepForever = 100 * 365 * 24 * time.Hour

const turnID = "6f1c2a52-3b5e-4c55-9f61-6f1f3a1d2e7b"

func clientEvent(id, kind string, at time.Time) domain.Event {
	return domain.Event{ID: id, RecordingID: turnID, Kind: kind, At: at}
}

func turn(events ...domain.Event) map[string]any {
	return map[string]any{"schema_version": domain.SchemaVersion, "summary": map[string]string{"title": "T", "preview": "hi", "model": "m"}, "events": events}
}

// handler is the routes over the use cases; a zero Retention keeps forever.
type handler struct {
	store     *fakeStore
	consent   captureapp.ConsentRepo
	trees     *trees
	retention time.Duration
}

func uploadHandler(store *fakeStore, consent captureapp.ConsentRepo) *handler {
	return &handler{store: store, consent: consent, trees: &trees{owned: true}}
}

func (h *handler) mux() *http.ServeMux {
	if h.retention == 0 {
		h.retention = keepForever
	}
	if h.trees == nil {
		h.trees = &trees{owned: true}
	}
	if h.consent == nil {
		h.consent = optedInThenOut
	}
	upload := captureapp.UploadTurn{Store: h.store, Consent: h.consent, Trees: h.trees, Clock: wallclock.Clock{}, Retention: h.retention}
	mux := http.NewServeMux()
	Register(mux, kit.Services{Experience: kit.Experience{Upload: &upload, Recordings: captureapp.Recordings{Store: h.store}},
		Clock: wallclock.Clock{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		kit.Error(w, slog.Default(), kit.CodeNotFound, fmt.Errorf("not found"))
	})
	return mux
}

// as is r from user, an admin when admin is set; "" is no caller.
func as(r *http.Request, user string, admin bool) *http.Request {
	if user == "" {
		return r
	}
	return r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: kernel.OwnerID(user), Admin: admin}))
}

// putTurn uploads body as alice's turn id.
func putTurn(t *testing.T, h *handler, id string, body any) (*httptest.ResponseRecorder, captureapp.UploadResult) {
	t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	response := httptest.NewRecorder()
	h.mux().ServeHTTP(response, as(httptest.NewRequest(http.MethodPut, "/v1/experience/turns/"+id, bytes.NewReader(raw)), "alice", false))
	var result captureapp.UploadResult
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return response, result
}

func serve(mux http.Handler, method, path, body, user string, admin bool) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, as(httptest.NewRequest(method, path, strings.NewReader(body)), user, admin))
	return response
}

func eventIDs(events []domain.Event) []string {
	var ids []string
	for _, e := range events {
		ids = append(ids, e.ID)
	}
	return ids
}
