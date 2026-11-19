package prefs

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestUpdateRejectsMalformedBodies(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"unknown field": {`{"memory_enabled":true,"memory_enabeld":false}`, `json: unknown field "memory_enabeld"`},
		"only unknown":  {`{"theme":"dark"}`, `json: unknown field "theme"`},
		"empty object":  {`{}`, "no preference field set"},
		"wrong type":    {`{"memory_enabled":"yes"}`, "cannot unmarshal string into Go struct field PreferencesPatch.memory_enabled"},
		"not json":      {`memory_enabled=true`, "invalid character"},
		"over the cap":  {`{"memory_enabled":true` + strings.Repeat(" ", maxBody) + `}`, "request body too large"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			rec := put(t, router(f.deps(false)), "alice", tc.body)
			var b map[string]string
			_ = json.Unmarshal(rec.Body.Bytes(), &b)
			if rec.Code != http.StatusBadRequest || !strings.HasPrefix(b["error"], "invalid preferences: ") || !strings.Contains(b["error"], tc.want) {
				t.Fatalf("got %d %s, want 400 containing %q", rec.Code, rec.Body, tc.want)
			}
			if calls := f.setCalls(); len(calls) != 0 || f.readCount() != 0 {
				t.Fatalf("rejected body reached an owner: sets %v, reads %d", calls, f.readCount())
			}
		})
	}
}

func TestShippedClientPutMergesOneSwitch(t *testing.T) {
	f := newFake()
	f.prefs["alice"] = Preferences{ExperienceImprovementEnabled: true, ManualChannelSwitch: true}
	// Exactly what the shipped frontend sends when toggling memory.
	rec := put(t, router(f.deps(false)), "alice", `{"memory_enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	if calls := f.setCalls(); !slices.Equal(calls, []string{"memory"}) {
		t.Fatalf("PUT must write only the sent switch: %v", calls)
	}
	want := `{"experience_improvement_enabled":true,"memory_enabled":true,"manual_channel_switch":true}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("response = %s, want the merged value %s", got, want)
	}
}

func TestGetReadsEachOwner(t *testing.T) {
	f := newFake()
	f.prefs["alice"] = Preferences{MemoryEnabled: true, ManualChannelSwitch: true}
	f.prefs["bob"] = Preferences{ExperienceImprovementEnabled: true}
	for owner, want := range map[string]string{
		"alice": `{"experience_improvement_enabled":false,"memory_enabled":true,"manual_channel_switch":true}`,
		"bob":   `{"experience_improvement_enabled":true,"memory_enabled":false,"manual_channel_switch":false}`,
		"carol": `{"experience_improvement_enabled":false,"memory_enabled":false,"manual_channel_switch":false}`,
	} {
		rec := httptest.NewRecorder()
		router(f.deps(false)).ServeHTTP(rec, as(httptest.NewRequest(http.MethodGet, "/v1/preferences", nil), kernel.OwnerID(owner)))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Fatalf("GET as %s = %d %s, want %s", owner, rec.Code, got, want)
		}
	}
}

// Two concurrent PUTs of different switches both end true (row 53).
func TestConcurrentPutsOfDifferentSwitchesBothHold(t *testing.T) {
	f := newFake()
	h := router(f.deps(false))
	var wg sync.WaitGroup
	for _, body := range []string{`{"memory_enabled":true}`, `{"experience_improvement_enabled":true}`} {
		wg.Go(func() {
			if rec := put(t, h, "alice", body); rec.Code != http.StatusOK {
				t.Errorf("PUT %s = %d", body, rec.Code)
			}
		})
	}
	wg.Wait()
	if got := f.prefs["alice"]; !got.MemoryEnabled || !got.ExperienceImprovementEnabled {
		t.Fatalf("a concurrent PUT reset the other switch: %+v", got)
	}
}

// PUT is the only write method; the old router answered every other one
// on both paths with its plain-text 404 (difftest s14 "post").
func TestUpdateOnlyOneWriteMethod(t *testing.T) {
	f := newFake()
	h := router(f.deps(false))
	for _, tc := range []struct{ method, path string }{
		{http.MethodPatch, "/v1/preferences"}, {http.MethodPost, "/v1/preferences"},
		{http.MethodDelete, "/v1/preferences"}, {http.MethodPost, "/v1/preferences/events"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, as(httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"memory_enabled":true}`)), "alice"))
		if rec.Code != http.StatusNotFound || rec.Body.String() != "404 page not found\n" {
			t.Fatalf("%s %s = %d %q, want the old plain 404", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if calls := f.setCalls(); len(calls) != 0 {
		t.Fatalf("another method wrote: %v", calls)
	}
}

func TestStorageFailureIsInternal(t *testing.T) {
	f := newFake()
	f.err = errors.New("db down")
	h := router(f.deps(false))
	for _, m := range []string{http.MethodGet, http.MethodPut} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, as(httptest.NewRequest(m, "/v1/preferences", strings.NewReader(`{"memory_enabled":true}`)), "alice"))
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db down") {
			t.Fatalf("%s = %d %s, want 500 without the store's text", m, rec.Code, rec.Body)
		}
	}
}

// Old system: the three switches were one row written in one Tx. A PUT
// naming them all whose second write fails applies none of them.
func TestPutIsAllOrNothing(t *testing.T) {
	for _, failOn := range []string{"memory", "consent", "manual"} {
		t.Run(failOn, func(t *testing.T) {
			f := newFake()
			f.err, f.failOn = errors.New("write refused"), failOn
			h := router(f.deps(false))
			rec := put(t, h, "alice", `{"memory_enabled":true,"experience_improvement_enabled":true,"manual_channel_switch":true}`)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("PUT = %d %s, want 500", rec.Code, rec.Body)
			}
			if got, _ := f.value("alice"); got != (Preferences{}) {
				t.Fatalf("after a refused write the values are %+v, want none applied", got)
			}
			if calls := f.setCalls(); len(calls) != 0 {
				t.Fatalf("writes left committed: %v", calls)
			}
		})
	}
}

func TestUnauthenticatedIs401(t *testing.T) {
	f := newFake()
	h := router(f.deps(true))
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/preferences"}, {http.MethodPut, "/v1/preferences"}, {http.MethodGet, "/v1/preferences/events"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"memory_enabled":true}`)))
		if rec.Code != http.StatusUnauthorized || len(f.setCalls()) != 0 {
			t.Fatalf("%s %s = %d", tc.method, tc.path, rec.Code)
		}
	}
}
