package experience

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
)

// A turn is one recording: its id derives from the caller and the turn id,
// so a repeated upload writes the same recording again.
func TestExperienceUploadStoresTheTurnAsOneRecording(t *testing.T) {
	store := &fakeStore{}
	h := uploadHandler(store, optedInThenOut)
	body := turn(clientEvent("a", "ui_action", consentStart.Add(time.Minute)), clientEvent("b", "stream_chunk", consentStart.Add(3*time.Minute)))
	for range 2 {
		if response, result := putTurn(t, h, strings.ToUpper(turnID), body); response.Code != http.StatusOK || result.Accepted != 2 {
			t.Fatalf("got %d %+v", response.Code, result)
		}
	}
	if len(store.puts) != 2 || store.puts[0].capture.ID != store.puts[1].capture.ID {
		t.Fatalf("puts %+v", store.puts)
	}
	got := store.puts[0]
	c := got.capture
	if c.ID != "client:alice:"+turnID || c.Source != "client" || c.UserID != "alice" || c.Title != "T" || c.Preview != "hi" || c.Model != "m" ||
		c.DurationMS != 2*60*1000 || c.EventCount != 2 || c.HasError || len(c.Incomplete) != 0 {
		t.Fatalf("capture %+v", c)
	}
	for _, e := range got.events {
		if e.UserID != "alice" || e.Source != "client" || e.RecordingID != c.ID || e.ReceivedAt.IsZero() {
			t.Fatalf("event not bound: %+v", e)
		}
	}
}

// No count limit: a long turn is one upload.
func TestExperienceUploadAcceptsManyEvents(t *testing.T) {
	store := &fakeStore{}
	events := make([]domain.Event, 1500)
	for i := range events {
		events[i] = clientEvent(fmt.Sprint(i), "stream_chunk", consentStart.Add(time.Minute))
	}
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(events...))
	if response.Code != http.StatusOK || result.Accepted != 1500 || len(store.only(t).events) != 1500 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
}

func TestExperienceUploadRejectsMalformedTurn(t *testing.T) {
	at := consentStart.Add(time.Minute)
	ok := turn(clientEvent("a", "ui_action", at))
	// Just over the 20MB body limit, in one event body.
	huge := append([]byte(`{"schema_version":1,"events":[{"id":"a","kind":"ui_action","at":"2026-10-07T09:01:00Z","body":"`), bytes.Repeat([]byte("A"), maxTurnBytes)...)
	huge = append(huge, `"}]}`...)
	for name, c := range map[string]struct {
		id   string
		body any
	}{
		"turn id not a UUID": {"not-a-uuid", ok},
		"not json":           {turnID, []byte("{")},
		"wrong schema":       {turnID, map[string]any{"schema_version": 99, "events": []domain.Event{clientEvent("a", "ui_action", at)}}},
		"no events":          {turnID, turn()},
		"over 20MB":          {turnID, huge},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			if response, _ := putTurn(t, uploadHandler(store, optedInThenOut), c.id, c.body); response.Code != http.StatusBadRequest || len(store.puts) != 0 {
				t.Fatalf("got %d, %d puts", response.Code, len(store.puts))
			}
		})
	}
}

func TestExperienceUploadAfterSwitchOffKeepsEventsCapturedWhileOn(t *testing.T) {
	store := &fakeStore{}
	// The switch is off now; the turn mixes events from before, during and after.
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(
		clientEvent("before", "ui_action", consentStart.Add(-time.Minute)),
		clientEvent("during-1", "ui_action", consentStart.Add(time.Minute)),
		clientEvent("during-2", "stream_chunk", consentStart.Add(59*time.Minute)),
		clientEvent("after", "ui_action", consentStart.Add(2*time.Hour)),
		clientEvent("paused", "recording_paused", consentStart.Add(time.Hour+time.Second)),
	))
	if response.Code != http.StatusOK || result.Accepted != 3 || result.Rejected["outside_consent"] != 2 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	got := store.only(t)
	if fmt.Sprint(eventIDs(got.events)) != "[during-1 during-2 paused]" {
		t.Fatalf("stored %v", eventIDs(got.events))
	}
	if fmt.Sprint(got.capture.Incomplete) != "[paused outside_consent]" {
		t.Fatalf("incomplete %v", got.capture.Incomplete)
	}
}

// A turn wholly refused settles (200) and creates no recording.
func TestExperienceUploadWhollyRefusedCreatesNoRecording(t *testing.T) {
	store := &fakeStore{}
	response, result := putTurn(t, uploadHandler(store, fixedConsent{}), turnID, turn(
		clientEvent("a", "ui_action", consentStart),
		clientEvent("b", "recording_paused", consentStart), // never opted in: no marker either
	))
	if response.Code != http.StatusOK || result.Accepted != 0 || result.Rejected["outside_consent"] != 2 || len(store.puts) != 0 {
		t.Fatalf("got %d %+v, %d puts", response.Code, result, len(store.puts))
	}
}

// The device clock is corrected for consent and for the row's start, never in
// the stored events; a start past receipt is clamped to receipt.
func TestExperienceUploadCorrectsClientClockWithSentAt(t *testing.T) {
	now := time.Now().UTC()
	consent := fixedConsent{switches: []time.Time{now.Add(-time.Minute)}}
	store := &fakeStore{}
	skewed := now.Add(-time.Hour) // the device clock runs one hour behind
	body := turn(clientEvent("e", "ui_action", skewed))
	body["sent_at"] = skewed
	if response, result := putTurn(t, uploadHandler(store, consent), turnID, body); response.Code != http.StatusOK || result.Accepted != 1 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	got := store.only(t)
	if !got.events[0].At.Equal(skewed) {
		t.Fatal("stored capture time must stay as captured")
	}
	if d := got.capture.StartedAt.Sub(now); d < -time.Second || d > 5*time.Second {
		t.Fatalf("started_at %v, want about %v", got.capture.StartedAt, now)
	}

	store = &fakeStore{}
	ahead := turn(clientEvent("e", "ui_action", now.Add(time.Hour))) // no sent_at, clock ahead
	before := time.Now()
	if response, _ := putTurn(t, uploadHandler(store, consent), turnID, ahead); response.Code != http.StatusOK {
		t.Fatalf("got %d", response.Code)
	}
	if started := store.only(t).capture.StartedAt; started.Before(before.Add(-time.Microsecond)) || started.After(time.Now()) {
		t.Fatalf("started_at %v not clamped to receipt", started)
	}
}

// A turn older than retention would be swept at once: refused for good.
func TestExperienceUploadPastRetentionIsExpired(t *testing.T) {
	now := time.Now()
	store := &fakeStore{}
	h := uploadHandler(store, fixedConsent{switches: []time.Time{now.Add(-60 * 24 * time.Hour)}})
	h.retention = 30 * 24 * time.Hour
	response, result := putTurn(t, h, turnID, turn(clientEvent("a", "ui_action", now.Add(-31*24*time.Hour)), clientEvent("b", "ui_action", now)))
	if response.Code != http.StatusOK || result.Accepted != 0 || result.Rejected["expired"] != 2 || len(store.puts) != 0 {
		t.Fatalf("got %d %+v, %d puts", response.Code, result, len(store.puts))
	}
	if response, result := putTurn(t, h, turnID, turn(clientEvent("a", "ui_action", now.Add(-29*24*time.Hour)))); response.Code != http.StatusOK || result.Accepted != 1 {
		t.Fatalf("inside retention: got %d %+v", response.Code, result)
	}
}

// A browser may upload exactly the client kinds (API exchanges only as the
// turn's history read, below); server kinds and the kinds the turn recorder
// no longer has are refused.
func TestExperienceUploadAcceptsExactlyTheClientKinds(t *testing.T) {
	at := consentStart.Add(time.Minute)
	client := []string{"client_snapshot", "ui_action", "stream_open", "stream_response", "stream_chunk", "stream_end",
		"stream_identity", "recording_paused", "recording_error"}
	refused := []string{"navigation", "api_error", "activity_identity", "recording_start", "client_value",
		"run_snapshot", "llm_response_body", "llm_error", "provider_config", ""}
	var events []domain.Event
	for _, kind := range append(slices.Clone(client), refused...) {
		events = append(events, clientEvent("k-"+kind, kind, at))
	}
	store := &fakeStore{}
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(events...))
	if response.Code != http.StatusOK || result.Accepted != len(client) || result.Rejected["kind_not_allowed"] != len(refused) {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	if got := store.only(t).capture.Incomplete; fmt.Sprint(got) != "[paused rejected]" {
		t.Fatalf("incomplete %v", got)
	}
}

// The only API exchange a turn keeps is a GET /api/v1/sessions/{id} of its own
// session, request and response; every other call is refused as a kind.
func TestExperienceUploadKeepsOnlyTheTurnsOwnHistoryRead(t *testing.T) {
	at := consentStart.Add(time.Minute)
	call := func(id, kind, conn, method, url string) domain.Event {
		e := clientEvent(id, kind, at)
		e.ConnectionID, e.ThreadID = conn, "tree_a"
		if url != "" {
			e.Meta = json.RawMessage(`{"method":"` + method + `","url":"` + url + `"}`)
		}
		return e
	}
	identity := clientEvent("identity", "stream_identity", at)
	identity.ConnectionID, identity.ThreadID, identity.SessionID, identity.RunID = "s1", "tree_a", "session_a", "run_1"
	store := &fakeStore{}
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(
		identity,
		call("history", "api_request", "h1", "GET", "/api/v1/sessions/session_a"),
		call("history-reply", "api_response", "h1", "", ""),
		call("history-query", "api_request", "h2", "GET", "/api/v1/sessions/session_a?view=full"),
		call("other-session", "api_request", "o1", "GET", "/api/v1/sessions/session_b"),
		call("other-session-reply", "api_response", "o1", "", ""),
		call("subpath", "api_request", "x1", "GET", "/api/v1/sessions/session_a/inbox"),
		call("write", "api_request", "p1", "POST", "/api/v1/sessions/session_a"),
		call("global", "api_request", "g1", "GET", "/api/v1/models"),
		call("active", "api_request", "a1", "GET", "/api/v1/sessions/active"),
		call("no-connection", "api_request", "", "GET", "/api/v1/sessions/session_a"),
		call("stray-reply", "api_response", "z1", "", ""),
	))
	if response.Code != http.StatusOK || result.Accepted != 4 || result.Rejected["kind_not_allowed"] != 8 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	if got := fmt.Sprint(eventIDs(store.only(t).events)); got != "[identity history history-reply history-query]" {
		t.Fatalf("stored %s", got)
	}
}

// Content-free markers outlive consent; content does not.
func TestExperienceUploadOnlyMarkersOutliveConsent(t *testing.T) {
	late := consentStart.Add(2 * time.Hour)
	store := &fakeStore{}
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(
		clientEvent("in", "ui_action", consentStart.Add(time.Minute)),
		clientEvent("pause", "recording_paused", late),
		clientEvent("cut", "recording_error", late),
		clientEvent("chunk", "stream_chunk", late),
	))
	if response.Code != http.StatusOK || result.Accepted != 3 || result.Rejected["outside_consent"] != 1 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
}

// An id-like field with a control character (NUL included) or over 200 bytes
// refuses its event as invalid; the rest of the turn is stored.
func TestExperienceUploadRefusesInvalidIDsPerEvent(t *testing.T) {
	at := consentStart.Add(time.Minute)
	nul := clientEvent("nul", "stream_chunk", at)
	nul.ThreadID = "tree\x00"
	long := clientEvent("long", "stream_chunk", at)
	long.RunID = strings.Repeat("r", 201)
	conn := clientEvent("conn", "stream_chunk", at)
	conn.ConnectionID = "c\n"
	store := &fakeStore{}
	response, result := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(
		clientEvent("ok", "ui_action", at), nul, long, conn, clientEvent("no-time", "ui_action", time.Time{}),
	))
	if response.Code != http.StatusOK || result.Accepted != 1 || result.Rejected["invalid_event"] != 4 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	got := store.only(t)
	if fmt.Sprint(eventIDs(got.events)) != "[ok]" || fmt.Sprint(got.capture.Incomplete) != "[rejected]" {
		t.Fatalf("stored %v, incomplete %v", eventIDs(got.events), got.capture.Incomplete)
	}
}

// Events naming someone else's tree, or none, are refused; each distinct
// tree is read once, and the row takes its thread and run from the turn.
func TestExperienceUploadRefusesForeignThreads(t *testing.T) {
	at := consentStart.Add(time.Minute)
	inThread := func(id, thread string) domain.Event {
		e := clientEvent(id, "stream_chunk", at)
		e.ThreadID, e.RunID = thread, "run-"+thread
		return e
	}
	owner := &trees{mine: map[string]bool{"alices": true}}
	store := &fakeStore{}
	h := &handler{store: store, consent: optedInThenOut, trees: owner}
	response, result := putTurn(t, h, turnID, turn(
		clientEvent("unbound", "ui_action", at), inThread("mine-1", "alices"), inThread("mine-2", "alices"), inThread("foreign", "bobs"),
		inThread("not-an-id", "a:b"),
	))
	if response.Code != http.StatusOK || result.Accepted != 3 || result.Rejected["thread_not_owned"] != 2 {
		t.Fatalf("got %d %+v", response.Code, result)
	}
	if slices.Sort(owner.gets); fmt.Sprint(owner.gets) != "[alices bobs]" {
		t.Fatalf("ownership reads %v", owner.gets)
	}
	if c := store.only(t).capture; c.ThreadID != "alices" || c.RunID != "run-alices" {
		t.Fatalf("capture %+v", c)
	}
}

// has_error: a run error the client wrote into stream_end; a stop
// (cancelled) is never written there, so a bare stream_end is no error.
func TestExperienceUploadHasErrorFromRunError(t *testing.T) {
	at := consentStart.Add(time.Minute)
	for meta, want := range map[string]bool{
		`{"run_error":{"message":"boom","code":"upstream"}}`: true,
		`{"run_error":null}`: false,
		`{"status":200}`:     false,
		``:                   false,
	} {
		end := clientEvent("end", "stream_end", at)
		if meta != "" {
			end.Meta = json.RawMessage(meta)
		}
		store := &fakeStore{}
		if response, _ := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(clientEvent("a", "ui_action", at), end)); response.Code != http.StatusOK {
			t.Fatalf("%s: got %d", meta, response.Code)
		}
		if got := store.only(t).capture.HasError; got != want {
			t.Errorf("meta %s: has_error %v, want %v", meta, got, want)
		}
	}
}

// The client's truncation notice marks the turn truncated.
func TestExperienceUploadTruncatedTurn(t *testing.T) {
	at := consentStart.Add(time.Minute)
	cut := clientEvent("cut", "recording_error", at)
	cut.Meta = json.RawMessage(`{"recording_error":"truncated"}`)
	store := &fakeStore{}
	if response, _ := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(clientEvent("a", "ui_action", at), cut)); response.Code != http.StatusOK {
		t.Fatalf("got %d", response.Code)
	}
	if c := store.only(t).capture; fmt.Sprint(c.Incomplete) != "[truncated]" || c.HasError {
		t.Fatalf("capture %+v", c)
	}
}

func TestExperienceUploadOutagesAreRetryable(t *testing.T) {
	at := consentStart.Add(time.Minute)
	inThread := clientEvent("a", "ui_action", at)
	inThread.ThreadID = "t"
	down := errors.New("db down")
	for name, c := range map[string]struct {
		h    *handler
		want string
	}{
		"consent":   {&handler{store: &fakeStore{}, consent: fixedConsent{err: down}}, "consent history unavailable; retry turn"},
		"ownership": {&handler{store: &fakeStore{}, trees: &trees{err: down}}, "ownership check unavailable; retry turn"},
		"storage":   {&handler{store: &fakeStore{putErr: errors.New("blob store down")}}, "recording storage unavailable; retry turn"},
	} {
		response, _ := putTurn(t, c.h, turnID, turn(inThread))
		if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), c.want) {
			t.Errorf("%s outage: got %d %s", name, response.Code, response.Body.String())
		}
	}
}
