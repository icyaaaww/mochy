package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
)

// setConsent switches an owner the way the settings page does (the switch
// publishes a hint) and waits until the cache sees it.
type setConsent func(owner kernel.OwnerID, on bool)

// setupConsent is a recorder whose cache hears every switch, judging by the
// same ledgers; alice starts opted in.
func setupConsent(t *testing.T) (*memStore, *Recorder, setConsent) {
	t.Helper()
	store, ledgers, bus := newMemStore(), newSwitches(), newHub()
	cache := NewConsentCache(ledgers, bus, clock)
	runCache(t, cache)
	set := func(owner kernel.OwnerID, on bool) {
		t.Helper()
		ledgers.set(owner, on)
		bus.publish(owner)
		eventually(t, fmt.Sprintf("switch of %s becomes %v", owner, on), func() bool {
			got, known := cache.State(owner)
			return known && got == on
		})
	}
	set("alice", true)
	r := newRecorder(store, ledgers, cache, clock, testLimits())
	t.Cleanup(func() { r.Close() })
	return store, r, set
}

// answering reads the request, runs during (if any), then answers response.
func answering(response string, during func()) upstream {
	return func(egress.Request) (*http.Response, error) {
		if during != nil {
			during()
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(bytes.NewReader([]byte(response)))}, nil
	}
}

func runOf(run string) egress.Attempt {
	a := lineage
	a.Run = kernel.RunID(run)
	return a
}

// bodies is the request and response bytes of the stored calls, in order.
func bodies(events []domain.Event) (out []string) {
	for _, e := range events {
		if len(e.Body) > 0 {
			out = append(out, string(e.Body))
		}
	}
	return out
}

// Consent is read once per model call: a call made while opted out passes
// through unrecorded, the next one after opting in is stored.
func TestConsentIsReadPerCall(t *testing.T) {
	store, r, set := setupConsent(t)
	set("alice", false)
	callModel(t, t.Context(), r, answering("before consent", nil), "alice", runOf("per-call"), "q1")
	set("alice", true)
	callModel(t, t.Context(), r, answering("after consent", nil), "alice", runOf("per-call"), "q2")
	set("alice", false)
	callModel(t, t.Context(), r, answering("after disable", nil), "alice", runOf("per-call"), "q3")
	r.Close()
	rows, events := store.runRows("per-call")
	if got := bodies(events); len(rows) != 1 || fmt.Sprint(got) != "[q2 after consent]" {
		t.Fatalf("stored %d captures %q", len(rows), got)
	}
}

func TestTransportPreservesBytesAndIdentity(t *testing.T) {
	store, r, _ := setupConsent(t)
	input := []byte("{\"message\":\"重复  重复\\n中文\"}\n")
	output := []byte("data: {\"delta\":\"  \"}\n\ndata: {\"delta\":\"  \"}\n\n")
	up := upstream(func(req egress.Request) (*http.Response, error) {
		if !bytes.Equal(req.Body, input) {
			t.Errorf("upstream received %q", req.Body)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}, "Set-Cookie": {"secret"}},
			Body: io.NopCloser(bytes.NewReader(output))}, nil
	})
	a := egress.Attempt{Tree: "tree-a", Branch: "session-a", Run: "run-a", CatalogModelID: "m", Format: "openai"}
	callStart := time.Now()
	resp, err := Sender{Next: up, Rec: r}.Send(t.Context(), egress.Target{Location: egress.LocationServer, Owner: "alice"},
		egress.Request{Method: http.MethodPost, URL: "https://model.invalid/chat?key=secret", BaseURL: "https://model.invalid", Body: input,
			Header: http.Header{"Content-Type": {"application/json"}}, Auth: egress.Auth{Header: "Authorization", Value: kernel.NewSecret("secret")},
			Attempt: a})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for chunk, err := range resp.Body {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, chunk...)
	}
	if !bytes.Equal(got, output) {
		t.Fatalf("caller bytes changed: %q", got)
	}
	r.Close()
	captures, events := store.runRows("run-a")
	if len(captures) != 1 {
		t.Fatalf("%d captures for one call", len(captures))
	}
	c := captures[0]
	if c.ID != "server:"+events[0].CallID || c.Source != "server" || c.UserID != "alice" || c.ThreadID != "tree-a" || c.Model != "m" ||
		c.HasError || len(c.Incomplete) != 0 || c.EventCount != len(events) {
		t.Fatalf("capture row %+v", c)
	}
	if c.StartedAt.Before(callStart.Add(-time.Second)) || c.StartedAt.After(time.Now()) {
		t.Fatalf("started_at %v is not the call start", c.StartedAt)
	}
	want := []string{"provider_config", "llm_request", "llm_request_body", "llm_request_body_end", "llm_response", "llm_response_body", "llm_response_body_end"}
	var kinds []string
	var sent, received []byte
	for i, e := range events {
		if e.ThreadID != "tree-a" || e.SessionID != "session-a" || e.RunID != "run-a" || e.RecordingID != c.ID || e.CallID != events[0].CallID {
			t.Fatal("lost identity")
		}
		if e.At.IsZero() || e.ReceivedAt.IsZero() || e.Sequence != int64(i+1) || (i > 0 && e.OffsetMS < events[i-1].OffsetMS) {
			t.Fatalf("event %d clocks: at %v seq %d offset %v", i, e.At, e.Sequence, e.OffsetMS)
		}
		kinds = append(kinds, e.Kind)
		switch e.Kind {
		case "llm_request_body":
			sent = append(sent, e.Body...)
		case "llm_response_body":
			received = append(received, e.Body...)
		}
		if bytes.Contains(e.Meta, []byte("secret")) {
			t.Fatalf("credential in recording: %s", e.Meta)
		}
	}
	if string(events[0].Meta) != `{"base_url":"https://model.invalid","format":"openai","model":"m"}` {
		t.Fatalf("provider_config %s", events[0].Meta)
	}
	if fmt.Sprint(kinds) != fmt.Sprint(want) || events[0].OffsetMS > 1000 {
		t.Fatalf("events %v (first offset %v), want %v from the call start", kinds, events[0].OffsetMS, want)
	}
	if !bytes.Equal(sent, input) || !bytes.Equal(received, output) {
		t.Fatalf("recorded bytes changed: %q %q", sent, received)
	}
}

// bob never opted in (the cache may not know yet, so the call is recorded);
// alice opted out. Neither is stored.
func TestDefaultOffAndDisabledStoreNothing(t *testing.T) {
	store, r, set := setupConsent(t)
	callModel(t, t.Context(), r, answering("a", nil), "bob", runOf("off"), "q")
	set("alice", false)
	callModel(t, t.Context(), r, answering("a", nil), "alice", runOf("off"), "q")
	r.Close()
	if rows, _ := store.runRows("off"); len(rows) != 0 {
		t.Fatalf("default-off or disabled owner stored: %+v", rows)
	}
}

func TestConnectionFailureStillRecordsCompleteRequest(t *testing.T) {
	store, r, _ := setupConsent(t)
	payload := "{\"input\":\"中  文\"}\n"
	refused := upstream(func(egress.Request) (*http.Response, error) { return nil, errors.New("connection refused") })
	if _, err := postAs(t, t.Context(), r, refused, "alice", runOf("failed-connect"), payload); err == nil {
		t.Fatal("expected connection failure")
	}
	r.Close()
	rows, events := store.runRows("failed-connect")
	var raw []byte
	for _, e := range events {
		if e.Kind == "llm_request_body" {
			raw = append(raw, e.Body...)
		}
	}
	if string(raw) != payload {
		t.Fatalf("lost unsent body: %q", raw)
	}
	if len(rows) != 1 || !rows[0].HasError || events[len(events)-1].Kind != "llm_error" {
		t.Fatalf("failed call not stored as an error: %+v", rows)
	}
}

// staleInstance is a second server whose consent cache never hears about
// switches (its hint was lost): it read the switch once and keeps it. The
// switch is saved through another instance, into the one ledger.
func staleInstance(t *testing.T, cacheReads ConsentRepo) (*memStore, *Recorder, *switches) {
	t.Helper()
	store, ledgers := newMemStore(), newSwitches()
	if cacheReads == nil {
		cacheReads = ledgers
	}
	cache := NewConsentCache(cacheReads, newHub(), clock)
	runCache(t, cache)
	r := newRecorder(store, ledgers, cache, clock, testLimits())
	t.Cleanup(func() { r.Close() })
	return store, r, ledgers
}

// An instance whose cache still says on after the owner switched off keeps
// recording, but nothing captured after the switch is stored: the ledger is
// the authority, event by event. A call cut by the switch keeps what came
// before it and is marked outside_consent; a call made after it is not
// stored.
func TestStaleCacheCannotStorePastOptOut(t *testing.T) {
	store, r, ledgers := staleInstance(t, nil)
	ledgers.set("alice", true)
	callModel(t, t.Context(), r, answering("answered after opt-out", func() {
		ledgers.set("alice", false) // saved elsewhere; this cache keeps on
	}), "alice", runOf("stale-run"), "asked inside")
	callModel(t, t.Context(), r, answering("answered after", nil), "alice", runOf("stale-run"), "asked after")
	r.Close()
	rows, events := store.runRows("stale-run")
	if got := bodies(events); len(rows) != 1 || fmt.Sprint(got) != "[asked inside]" {
		t.Fatalf("stored %d captures %q, want only what was captured inside consent", len(rows), got)
	}
	if fmt.Sprint(rows[0].Incomplete) != "[outside_consent]" {
		t.Fatalf("incomplete %v", rows[0].Incomplete)
	}
}

func TestStaleCacheResumedConsentStoresBothParts(t *testing.T) {
	store, r, ledgers := staleInstance(t, nil)
	ledgers.set("alice", true)
	callModel(t, t.Context(), r, answering("first answer", nil), "alice", runOf("resumed-run"), "first")
	ledgers.set("alice", false)
	callModel(t, t.Context(), r, answering("paused answer", nil), "alice", runOf("resumed-run"), "paused")
	ledgers.set("alice", true)
	callModel(t, t.Context(), r, answering("resumed answer", nil), "alice", runOf("resumed-run"), "resumed")
	r.Close()
	rows, events := store.runRows("resumed-run")
	if got := bodies(events); len(rows) != 2 || fmt.Sprint(got) != "[first first answer resumed resumed answer]" {
		t.Fatalf("stored %d captures %q, want the paused call missing", len(rows), got)
	}
}

// A switch the cache cannot read is unknown: capture goes on and the ledger
// decides, per owner.
func TestUnknownConsentIsDecidedByTheStore(t *testing.T) {
	unreadable := newSwitches()
	unreadable.fail(errors.New("preferences store down"))
	store, r, ledgers := staleInstance(t, unreadable)
	ledgers.set("alice", true) // carol never opted in
	for _, owner := range []kernel.OwnerID{"alice", "carol"} {
		callModel(t, t.Context(), r, answering("a", nil), owner, runOf("unknown-"+string(owner)), string(owner))
	}
	r.Close()
	if rows, _ := store.runRows("unknown-alice"); len(rows) != 1 {
		t.Fatalf("opted-in owner lost while the cache was unknown: %d captures", len(rows))
	}
	if rows, _ := store.runRows("unknown-carol"); len(rows) != 0 {
		t.Fatalf("never-opted-in owner stored: %+v", rows)
	}
}
