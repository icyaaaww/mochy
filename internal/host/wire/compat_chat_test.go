package wire

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

const sessions = "/api/v1/sessions/"

// A user stop over the real services (s5): the live stream and a
// reconnect both end with RUN_ERROR cancelled; a second cancel after the
// end is 200; the offset of the ended run's last frame resends it, one
// past its sealed tail is 404. The upstream stays held mid-stream through
// the stop, so the stop has to reach its read.
func TestCompatStopEndsStreamsCancelled(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		gate := fakeoai.NewGate()
		t.Cleanup(gate.Release)
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{"one", " two"}, Hold: gate, HoldBefore: 2})
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		live := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-stop", "", "go")))
		select {
		case <-gate.Reached():
		case <-time.After(10 * time.Second):
			t.Fatalf("upstream not reached; requests %d", len(up.Requests()))
		}
		seen := live.until("TEXT_MESSAGE_CONTENT")
		session, _ := seen[0].ev["sessionId"].(string)
		var out map[string]string
		p.call(http.MethodPost, sessions+session+"/cancel", nil, http.StatusOK, &out)
		checkCancelled(t, "live stream", append(seen, live.rest()...))

		events := sessions + session + "/events?offset="
		again := p.open(p.request(http.MethodGet, events+seen[1].id, nil)).rest()
		checkCancelled(t, "reconnect", again)

		p.call(http.MethodPost, sessions+session+"/cancel", nil, http.StatusOK, &out)
		if out["status"] != "cancelled" {
			t.Fatalf("second cancel = %v", out)
		}
		last, err := strconv.ParseInt(lastID(again), 10, 64)
		if err != nil {
			t.Fatalf("reconnect frames carry no id: %v", types(again))
		}
		if tail := p.open(p.request(http.MethodGet, fmt.Sprintf("%s%d", events, last), nil)).rest(); len(tail) < 3 {
			t.Fatalf("offset of the last frame = %v, want it resent", types(tail))
		}
		// Past the sealed tail nothing follows: 404, as the old rule.
		var nf map[string]string
		p.call(http.MethodGet, events+"999", nil, http.StatusNotFound, &nf)
		if nf["error"] != "run not found" {
			t.Fatalf("offset past the end = %v", nf)
		}
	})
}

// checkCancelled wants fs to end with the old RUN_ERROR of a user stop.
func checkCancelled(t *testing.T, name string, fs []frame) {
	t.Helper()
	if len(fs) == 0 {
		t.Fatalf("%s: no frames", name)
	}
	end := fs[len(fs)-1]
	if end.typ() != "RUN_ERROR" || end.ev["code"] != "cancelled" || end.ev["message"] != "run was cancelled" {
		t.Fatalf("%s ends %v (%v), want RUN_ERROR cancelled", name, end.ev, types(fs))
	}
}

// A chat sent while the process drains (s3) and a message queued on an
// idle branch: each answers its pending receipt, GET inbox lists it
// pending, and the next process delivers it once (inbox_delivered), after
// which GET inbox lists it delivered. A first process has served and
// stopped; A stands for a process in its drain's probe delay: not ready,
// and its loops claim nothing, so B is the next process.
func TestCompatDrainQueuesForTheNextProcess(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("late answer"), fakeoai.Text("idle answer"))
		first := newCompatProc(t, db)
		first.start()
		stop(t, first.rt)
		a := newCompatProc(t, db)
		a.configure(up)
		var rc map[string]any
		a.call(http.MethodPost, "/api/v1/chat", a.chat("run-late", "", "late message"), http.StatusAccepted, &rc)
		session, _ := rc["sessionId"].(string)
		if rc["status"] != "pending" || rc["deliver"] != "next_call" || rc["id"] == float64(0) || session == "" {
			t.Fatalf("receipt while draining = %v", rc)
		}
		inbox := sessions + session + "/inbox"
		checkInbox(t, a, inbox, rc["id"], "pending")

		b := newCompatProc(t, db)
		b.agent = a.agent
		b.start()
		delivered := waitDelivered(t, b, session, rc["id"])
		if delivered["submission_id"] != "run-late" {
			t.Fatalf("inbox_delivered %v", delivered)
		}
		checkInbox(t, b, inbox, rc["id"], "delivered")

		var q map[string]any
		b.call(http.MethodPost, inbox, map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": "idle message"}}}, http.StatusCreated, &q)
		checkInbox(t, b, inbox, q["id"], "")
		waitDelivered(t, b, session, q["id"])
		checkInbox(t, b, inbox, q["id"], "delivered")
		if n, m := answered(t, up, "late message"), answered(t, up, "idle message"); n != 1 || m != 1 {
			t.Fatalf("the late message was answered %d times, the idle one %d, want once each", n, m)
		}
	})
}

// checkInbox wants GET inbox to list item id with status (any when "").
func checkInbox(t *testing.T, p *compatProc, path string, id any, status string) {
	t.Helper()
	var l struct {
		Items []map[string]any `json:"items"`
	}
	p.call(http.MethodGet, path, nil, http.StatusOK, &l)
	for _, it := range l.Items {
		if it["id"] == id && (status == "" || it["status"] == status) {
			return
		}
	}
	t.Fatalf("GET inbox %v, want item %v %s", l.Items, id, status)
}

// waitDelivered waits for the session's latest run stream to deliver
// inbox item id, and returns that inbox_delivered value.
func waitDelivered(t *testing.T, p *compatProc, session string, id any) map[string]any {
	t.Helper()
	var delivered map[string]any
	testkit.Eventually(t, "the inbox item to reach the stream", testkit.Patience, func() bool {
		resp, err := testClient.Do(p.request(http.MethodGet, sessions+session+"/events", nil))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		s := &oldStream{t: t, resp: resp, sc: bufio.NewScanner(resp.Body)}
		for _, f := range s.rest() {
			v, _ := f.ev["value"].(map[string]any)
			if f.ev["name"] == "inbox_delivered" && v["inbox_id"] == id {
				delivered = v
				return true
			}
		}
		return false
	})
	return delivered
}

// answered counts the upstream calls whose trailing user segment (after the
// last assistant message, allowing trailing context injection nodes) holds
// text: the model calls that answered it.
func answered(t *testing.T, up *fakeoai.Server, text string) int {
	t.Helper()
	n := 0
	for _, r := range up.Requests() {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		for i := len(body.Messages) - 1; i >= 0; i-- {
			if body.Messages[i].Role == "assistant" {
				break
			}
			if body.Messages[i].Role == "user" && strings.Contains(fmt.Sprint(body.Messages[i].Content), text) {
				n++
				break
			}
		}
	}
	return n
}
