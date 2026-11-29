package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

var t0 = time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)

// texts are n text chunks after a TEXT_MESSAGE_START: old ids 2..n+2.
func texts(n int) []runevent.Event {
	evs := []runevent.Event{runevent.NewTextMessageStart("m")}
	for range n {
		evs = append(evs, runevent.NewTextMessageContent("m", "x"))
	}
	return evs
}

// Ports TestResumeSession_FindsActiveRun and _NoActiveRun.
func TestResumeFindsBranchRun(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(2)...)
	evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events", nil))
	if evs[0].m["type"] != "RUN_STARTED" || evs[0].m["runId"] != "run-1" || evs[0].m["resumeOffset"] != float64(0) {
		t.Fatalf("RUN_STARTED %v", evs[0].m)
	}
	if last := evs[len(evs)-1].m; last["type"] != "RUN_FINISHED" || last["runId"] != "run-1" || last["threadId"] != "t1" {
		t.Fatalf("terminal %v", last)
	}
	for _, path := range []string{"/v1/sessions/b-none/events", "/v1/sessions/a:b/events"} {
		rec := w.do(http.MethodGet, path, nil)
		if b := jsonBody(t, rec); rec.Code != http.StatusNotFound || b["error"] != "run not found" {
			t.Fatalf("%s: %d %v, want 404 run not found", path, rec.Code, b)
		}
	}
}

// Ports TestResumeSession_OffsetAndLastEventID and TestParseResumeOffset_FromRound.
func TestResumeCursorPrecedence(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(6)...)
	cases := []struct {
		name, query, lastID string
		resume              float64
	}{
		{"offset", "?offset=4", "", 4},
		{"offset beats header", "?offset=4", "6", 4},
		{"header", "", "5", 5},
		{"bad header is zero", "", "x", 0},
		{"bad header line break is zero", "", "5\r\nextra", 0},
		{"plus sign", "?offset=%2B5", "", 5},
		{"first repeated offset wins", "?offset=4&offset=6", "", 4},
		{"from=round wins", "?from=round&offset=4", "6", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hdr []string
			if c.lastID != "" {
				hdr = []string{"Last-Event-ID", c.lastID}
			}
			evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events"+c.query, nil, hdr...))
			if got := evs[0].m["resumeOffset"]; got != c.resume {
				t.Fatalf("resumeOffset %v, want %v", got, c.resume)
			}
		})
	}
	for _, q := range []string{"?offset=x", "?offset=-1", "?offset=9223372036854775808", "?offset=1e3", "?offset=%205", "?offset=0x10"} {
		rec := w.do(http.MethodGet, "/v1/sessions/b1/events"+q, nil)
		if b := jsonBody(t, rec); rec.Code != http.StatusBadRequest || b["error"] != "invalid offset" {
			t.Fatalf("%s: %d %v, want 400 invalid offset", q, rec.Code, b)
		}
	}
}

// chunks numbers cs consecutively from 1, so a test writes only each chunk's
// kind, gen and round.
func chunks(cs ...execdomain.Chunk) []execdomain.Chunk {
	for i := range cs {
		cs[i].Seq = int64(i + 1)
	}
	return cs
}

// Hostile cursors that no table row of TestResumeCursorPrecedence reaches:
// each gets a defined plan from a stream shaped to it, never a panic or an
// unbounded read.
func TestResumeHostileCursors(t *testing.T) {
	messages := 0
	data := func(gen int64, round int) execdomain.Chunk {
		messages++
		ev, err := json.Marshal(runevent.NewTextMessageStart(fmt.Sprintf("m%d", messages)))
		if err != nil {
			t.Fatal(err)
		}
		return execdomain.Chunk{Gen: gen, Round: round, Kind: execdomain.ChunkData, Payload: ev}
	}
	// Gen 1 wrote round 2 up to seq 8, then a takeover restarted round 2 as
	// gen 2 at seq 9: seqs 6 to 8 are voided, which are the old ids 5 to 7.
	// The id 8 is the takeover's own GenStart, which stays a valid cursor.
	takeover := chunks(
		execdomain.Chunk{Gen: 1, Round: 0, Kind: execdomain.ChunkGenStart},
		execdomain.Chunk{Gen: 1, Round: 1, Kind: execdomain.ChunkRound, After: "n0"},
		data(1, 1), data(1, 1), data(1, 1),
		execdomain.Chunk{Gen: 1, Round: 2, Kind: execdomain.ChunkRound, After: "n1"},
		data(1, 2), data(1, 2),
		execdomain.Chunk{Gen: 2, Round: 2, Kind: execdomain.ChunkGenStart},
		execdomain.Chunk{Gen: 2, Round: 2, Kind: execdomain.ChunkRound, After: "n1"},
		data(2, 2),
		execdomain.Chunk{Gen: 2, Round: 2, Kind: execdomain.ChunkSeal, Outcome: execdomain.Outcome{Status: execdomain.Completed}},
	)
	// A run that has not opened its first round when it is read.
	noRounds := chunks(
		execdomain.Chunk{Gen: 1, Kind: execdomain.ChunkGenStart},
		data(1, 0),
		execdomain.Chunk{Gen: 1, Kind: execdomain.ChunkSeal, Outcome: execdomain.Outcome{Status: execdomain.Completed}},
	)
	// lost is the plan for a cursor that names no chunk of the run: the stream
	// opens with RUN_STARTED, then the connection drops with nothing after.
	lost := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		evs := events(t, rec)
		if len(evs) != 1 || evs[0].m["type"] != "RUN_STARTED" {
			t.Fatalf("lost cursor: %v, want RUN_STARTED alone", evs)
		}
		if _, ok := evs[0].m["liveOffset"]; ok {
			t.Fatalf("lost cursor carries liveOffset: %v", evs[0].m)
		}
	}
	newRun := func(cs []execdomain.Chunk) *world {
		w := newWorld(t)
		w.addRun("x1", "b1", "run-1", nil, t0)
		w.streams["x1"] = cs
		return w
	}

	t.Run("offset inside a voided generation", func(t *testing.T) {
		w := newRun(takeover)
		for _, offset := range []int{5, 6, 7} {
			rec := w.do(http.MethodGet, fmt.Sprintf("/v1/sessions/b1/events?offset=%d", offset), nil)
			lost(t, rec)
			if got := events(t, rec)[0].m["resumeOffset"]; got != float64(offset+1) {
				t.Fatalf("offset %d: resumeOffset %v, want %d", offset, got, offset+1)
			}
		}
		// The last chunk before the voided range and the takeover's GenStart
		// are still the client's to resume from.
		for _, offset := range []int{4, 8} {
			evs := events(t, w.do(http.MethodGet, fmt.Sprintf("/v1/sessions/b1/events?offset=%d", offset), nil))
			if evs[0].m["resumeOffset"] != float64(offset) || evs[len(evs)-1].m["type"] != "RUN_FINISHED" {
				t.Fatalf("offset %d: %v", offset, evs)
			}
		}
	})
	t.Run("largest offset", func(t *testing.T) {
		w := newRun(takeover)
		lost(t, w.do(http.MethodGet, fmt.Sprintf("/v1/sessions/b1/events?offset=%d", int64(math.MaxInt64)), nil))
	})
	t.Run("from=round before the first round", func(t *testing.T) {
		w := newRun(noRounds)
		evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events?from=round", nil))
		start := evs[0].m
		if start["type"] != "RUN_STARTED" || start["resumeOffset"] != float64(0) || start["roundAfter"] != nil {
			t.Fatalf("RUN_STARTED %v, want the stream's start and no roundAfter", start)
		}
		if evs[len(evs)-1].m["type"] != "RUN_FINISHED" {
			t.Fatalf("frames %v, want the whole stream", evs)
		}
	})
}

// from=round reports the round mark's After as roundAfter.
func TestResumeFromRoundReportsRoundAfter(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(1)...)
	evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events?from=round", nil))
	if evs[0].m["roundAfter"] != "n0" || evs[0].m["liveOffset"] != float64(5) {
		t.Fatalf("RUN_STARTED %v, want roundAfter n0 liveOffset 5", evs[0].m)
	}
}

// Row 52: a run that ended with nothing after the offset is not found; the
// branch's last run is resumed when none is active.
func TestResumeEndedRun(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", ptr(rundomain.Completed()), t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(2)...)
	if rec := w.do(http.MethodGet, "/v1/sessions/b1/events?offset=5", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("after the end: %d %s, want 404", rec.Code, rec.Body.String())
	}
	evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events?offset=3", nil))
	if evs[1].id != 3 || evs[len(evs)-1].m["type"] != "RUN_FINISHED" {
		t.Fatalf("ended run resumed at 3: %v", evs)
	}
}

// Ports TestRunStartedCarriesOriginalStartTime (row 14).
func TestResumeCarriesOriginalStart(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(1)...)
	evs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events?offset=2", nil))
	if evs[0].m["startedAt"] != t0.Format(time.RFC3339) {
		t.Fatalf("startedAt %v, want %s", evs[0].m["startedAt"], t0.Format(time.RFC3339))
	}
}

// Ports TestCancelRunHandler_Success/_NotFound/_InternalError.
func TestCancelSession(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	rec := w.do(http.MethodPost, "/v1/sessions/b1/cancel", nil)
	if b := jsonBody(t, rec); rec.Code != http.StatusOK || b["status"] != "cancelled" {
		t.Fatalf("%d %v, want 200 cancelled", rec.Code, b)
	}
	if len(w.cancels) != 1 || w.cancels[0].ID != "x1" || w.cancels[0].Owner != owner || w.cancels[0].Reason != execdomain.UserStop {
		t.Fatalf("cancels %+v", w.cancels)
	}
	for _, path := range []string{"/v1/sessions/b-none/cancel", "/v1/sessions/a:b/cancel"} {
		if rec := w.do(http.MethodPost, path, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d, want 404", path, rec.Code)
		}
	}
	w.cancelErr = execapp.ErrNotFound
	if rec := w.do(http.MethodPost, "/v1/sessions/b1/cancel", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("exec gone: %d, want 404", rec.Code)
	}
	w.cancelErr = errors.New("db down")
	if rec := w.do(http.MethodPost, "/v1/sessions/b1/cancel", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("store error: %d, want 500", rec.Code)
	}
}

// Ports CancelRun's fallback to the latest stream (s5): a second cancel
// after the run ended answers 200 cancelled and stops nothing; a branch
// that never had a run is still 404.
func TestCancelSessionAfterRunEnded(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", ptr(rundomain.Stopped()), t0)
	rec := w.do(http.MethodPost, "/v1/sessions/b1/cancel", nil)
	if b := jsonBody(t, rec); rec.Code != http.StatusOK || b["status"] != "cancelled" {
		t.Fatalf("%d %v, want 200 cancelled", rec.Code, b)
	}
	if len(w.cancels) != 0 {
		t.Fatalf("cancelled %+v, want nothing for an ended run", w.cancels)
	}
	if rec := w.do(http.MethodPost, "/v1/sessions/b-none/cancel", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("branch without runs: %d, want 404", rec.Code)
	}
}

func ptr[T any](v T) *T { return &v }

// Ports TestCancelRunIDHTTPRoute: runs cancel stops by the client's runId;
// a delivered receipt is 409 INBOX_NOT_PENDING.
func TestCancelRunID(t *testing.T) {
	w := newWorld(t)
	rec := w.do(http.MethodPost, "/v1/runs/run-1/cancel", nil)
	if b := jsonBody(t, rec); rec.Code != http.StatusOK || b["status"] != "cancelled" {
		t.Fatalf("%d %v, want 200 cancelled", rec.Code, b)
	}
	if len(w.stopKeys) != 1 || w.stopKeys[0] != "run-1" {
		t.Fatalf("stopped %v, want the key run-1", w.stopKeys)
	}
	w.do(http.MethodPost, "/v1/runs/run.odd/cancel", nil)
	if k := w.stopKeys[1]; k != "run.odd" {
		t.Fatalf("odd runId stopped under %q, want the runId as given", k)
	}
	if rec := w.do(http.MethodPost, "/v1/runs/delegate:r1:c1/cancel", nil); rec.Code != http.StatusBadRequest || len(w.stopKeys) != 2 {
		t.Fatalf("reserved runId: %d, stopped %v", rec.Code, w.stopKeys)
	}
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("w: %w", rundomain.ErrReceiptDelivered), http.StatusConflict, "INBOX_NOT_PENDING"},
		{execapp.ErrNotFound, http.StatusNotFound, ""},
		{errors.New("db down"), http.StatusInternalServerError, "INTERNAL"},
	}
	for _, c := range cases {
		w.stopErr = c.err
		rec := w.do(http.MethodPost, "/v1/runs/run-1/cancel", nil)
		if b := jsonBody(t, rec); rec.Code != c.status || (c.code != "" && b["code"] != c.code) {
			t.Fatalf("%v: %d %v, want %d %s", c.err, rec.Code, b, c.status, c.code)
		}
	}
}

// Ports TestListActiveRunsHandler_Empty/_ReturnsEntries (commits-1#47:
// sorted by startedAt; agentName restored).
func TestListActiveRuns(t *testing.T) {
	w := newWorld(t)
	rec := w.do(http.MethodGet, "/v1/sessions/active", nil)
	if b := jsonBody(t, rec); rec.Code != http.StatusOK || fmt.Sprint(b["runs"]) != "[]" {
		t.Fatalf("empty: %d %v", rec.Code, b)
	}
	w.addRun("x2", "b2", "run-2", nil, t0.Add(time.Minute))
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.addRun("x0", "b0", "run-0", ptr(rundomain.Completed()), t0)
	b := jsonBody(t, w.do(http.MethodGet, "/v1/sessions/active", nil))
	runs, _ := b["runs"].([]any)
	if len(runs) != 2 {
		t.Fatalf("runs %v, want the two running", b["runs"])
	}
	first, _ := runs[0].(map[string]any)
	want := map[string]any{"threadId": "t1", "sessionId": "b1", "runId": "run-1", "agentId": "builtin:chat",
		"mode": "chat", "agentName": "Chat", "userId": "", "startedAt": t0.Format(time.RFC3339)}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("runs[0].%s = %v, want %v", k, first[k], v)
		}
	}
	if second, _ := runs[1].(map[string]any); second["runId"] != "run-2" {
		t.Fatalf("order %v", runs)
	}
}

// Active runs of a saved user agent expose the frozen preset display name
// rather than its opaque ID, while inline runs omit both agent fields.
func TestListActiveRunsSavedAndInlineAgents(t *testing.T) {
	w := newWorld(t)
	w.addConfigRun("x1", "b1", "run-saved", agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefUser, ID: "agent_rev", Version: 1},
		Name:   "Code Reviewer",
		Model:  "mdl1",
		Mode:   agentdomain.ModeAgent,
	}, nil, t0)
	w.addConfigRun("x2", "b2", "run-inline", agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefInline},
		Model:  "mdl1",
		Mode:   agentdomain.ModeAgent,
	}, nil, t0.Add(time.Second))

	b := jsonBody(t, w.do(http.MethodGet, "/v1/sessions/active", nil))
	runs, _ := b["runs"].([]any)
	if len(runs) != 2 {
		t.Fatalf("runs = %v, want 2", b["runs"])
	}
	saved, _ := runs[0].(map[string]any)
	if saved["agentId"] != "agent_rev" || saved["agentName"] != "Code Reviewer" || saved["mode"] != "agent" {
		t.Fatalf("saved active run = %v", saved)
	}
	inline, _ := runs[1].(map[string]any)
	for _, k := range []string{"agentId", "agentName"} {
		if _, ok := inline[k]; ok {
			t.Fatalf("inline active run carries %s: %v", k, inline)
		}
	}
}

func TestResumeMaximumCursorIsLost(t *testing.T) {
	w := newWorld(t)
	w.addRun("x1", "b1", "run-1", nil, t0)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, texts(2)...)
	fs := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events?offset=9223372036854775807", nil))
	if len(fs) != 1 || fs[0].m["type"] != "RUN_STARTED" {
		t.Fatalf("lost cursor frames = %v", fs)
	}
}
