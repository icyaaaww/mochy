package wire

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Main #163 on the real stack: a round that thinks and then answers sends
// the old CUSTOM reasoning_duration after the events of the chunk that
// ended the thought (so after its REASONING_END, before the round closes
// the text), naming the message that holds the thought; the history's extra._reasoning_ms of
// that message is the same number; a reconnect to the ended run resends
// the same event.
func TestCompatReasoningDuration(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		gate := fakeoai.NewGate()
		// Chunks: role, the thought, then the answer, held until the gate opens.
		up := fakeoai.New(t, fakeoai.Reply{Reasoning: []string{"weighing it"}, Content: []string{"the answer"},
			Hold: gate, HoldBefore: 2})
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		live := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-think", "", "think first")))
		reached(t, gate)
		// The gate only says the thought left the upstream. Its timer starts
		// when the run shows it, so wait for that before the thought takes
		// its time; otherwise a slow reader can take the thought and the
		// answer together and time nothing.
		fs := live.until("REASONING_MESSAGE_CONTENT")
		time.Sleep(20 * time.Millisecond)
		gate.Release()
		fs = append(fs, live.rest()...)
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("chat ended %v (%v)", end.ev, types(fs))
		}
		session, _ := fs[0].ev["sessionId"].(string)
		at, d := reasoningDuration(t, fs)
		if end, text := index(fs, "REASONING_END"), index(fs, "TEXT_MESSAGE_END"); end < 0 || at < end || at > text {
			t.Fatalf("reasoning_duration at %d, want after REASONING_END and with the chunk that ended it, "+
				"before TEXT_MESSAGE_END: %v", at, types(fs))
		}
		ms, _ := d["duration_ms"].(float64)
		if ms <= 0 {
			t.Fatalf("duration_ms = %v, want the thought's time", d["duration_ms"])
		}

		h := p.history(session)
		if len(h.Messages) != 2 || h.Messages[1].Role != "assistant" {
			t.Fatalf("history = %+v", h.Messages)
		}
		a := h.Messages[1]
		if a.Extra["_reasoning_ms"] != ms {
			t.Fatalf("history _reasoning_ms = %v (%T), stream duration_ms %v", a.Extra["_reasoning_ms"], a.Extra["_reasoning_ms"], ms)
		}
		if a.Extra["_message_uid"] != d["message_id"] {
			t.Fatalf("reasoning_duration names %v, the thinking message is %v", d["message_id"], a.Extra["_message_uid"])
		}
		if _, has := h.Messages[0].Extra["_reasoning_ms"]; has {
			t.Fatalf("the user message has _reasoning_ms: %v", h.Messages[0].Extra)
		}

		again := p.open(p.request(http.MethodGet, sessions+session+"/events", nil)).rest()
		if _, rd := reasoningDuration(t, again); !reflect.DeepEqual(rd, d) {
			t.Fatalf("reconnect reasoning_duration %v, live %v", rd, d)
		}
	})
}

// reasoningDuration is the index and value of fs's one reasoning_duration.
func reasoningDuration(t *testing.T, fs []frame) (int, map[string]any) {
	t.Helper()
	at := -1
	for i, f := range fs {
		if f.typ() == "CUSTOM" && f.ev["name"] == "reasoning_duration" {
			if at >= 0 {
				t.Fatalf("reasoning_duration twice: %v", types(fs))
			}
			at = i
		}
	}
	if at < 1 {
		t.Fatalf("no reasoning_duration: %v", types(fs))
	}
	v, _ := fs[at].ev["value"].(map[string]any)
	return at, v
}

// index is the index of fs's first frame of type typ, -1 when none.
func index(fs []frame, typ string) int {
	for i, f := range fs {
		if f.typ() == typ {
			return i
		}
	}
	return -1
}
