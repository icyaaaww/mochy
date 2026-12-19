//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// compatSeen is what a client of the old routes saw on one stream.
type compatSeen struct {
	code     int
	session  string
	frames   []string
	saidDone bool              // a text delta "done" came by
	body     map[string]string // a refusal's {code, error}
	err      error
}

// terminal is the terminal frame the stream ended with, "" when it ended
// without one.
func (s compatSeen) terminal() string {
	if n := len(s.frames); n > 0 && (s.frames[n-1] == "RUN_FINISHED" || s.frames[n-1] == "RUN_ERROR") {
		return s.frames[n-1]
	}
	return ""
}

// readCompat reads one old-route stream to its terminal frame or to its
// end. It never fails the test: it runs beside others on goroutines.
func (c *client) readCompat(method, path string, body []byte) compatSeen {
	req := c.request(method, path, nil)
	if body != nil {
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{}).Do(req) // no overall timeout: the stream is held
	if err != nil {
		return compatSeen{err: err}
	}
	defer resp.Body.Close()
	out := compatSeen{code: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&out.body)
		return out
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Event struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
			} `json:"event"`
			Type      string `json:"type"`
			Delta     string `json:"delta"`
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			out.err = fmt.Errorf("frame %.200q: %w", line, err)
			return out
		}
		typ, delta := ev.Event.Type, ev.Event.Delta
		if typ == "" {
			typ, delta = ev.Type, ev.Delta
		}
		if typ == "RUN_STARTED" && ev.SessionID != "" {
			out.session = ev.SessionID
		}
		if typ == "TEXT_MESSAGE_CONTENT" && delta == "done" {
			out.saidDone = true
		}
		out.frames = append(out.frames, typ)
		if typ == "RUN_FINISHED" || typ == "RUN_ERROR" {
			return out
		}
	}
	return out // the stream ended; a cut one ends without a terminal frame
}

const (
	// loadSessions is how many old-client chats are in flight, each with a
	// second reader on its session: twice as many open streams.
	loadSessions = 50
	// loadQueued is how many messages arrive while the server drains.
	loadQueued = 10
)

// label is a message no other message's text contains.
func label(prefix string, i int) string { return fmt.Sprintf("[%s-%03d]", prefix, i) }

// Drain under load: fifty old-client chats stream, each with a second
// reader of its session (a hundred open streams), every model call held,
// when the server is told to stop. Messages sent while it drains are
// accepted (202), never refused. When the drain closes the streams, each of
// the hundred ends without a terminal frame: none carries a RUN_FINISHED or
// a RUN_ERROR for a run that was still going. The server leaves by
// draining, not at its deadline. The server started next finishes every run
// and answers every queued message, each exactly once: the model is asked
// once for each message of the queue, and twice for each of the others (a
// tool round and the reply).
func TestDrainUnderLoad(t *testing.T) {
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	// The probe window is where late sends are accepted; it is long enough
	// for the ten of them, and its end is waited for, not guessed.
	flags := []string{"--drain-grace", "5m", "--drain-probe-delay", "15s"}
	gate := fakeoai.NewGate()
	t.Cleanup(gate.Release)
	up := fakeoai.New(t)
	for i := range loadSessions {
		up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_" + strconv.Itoa(i), Name: "update_plan", Arguments: todoArgs}},
			Hold: gate, HoldBefore: 0})
	}
	for range loadSessions + loadQueued {
		up.Enqueue(fakeoai.Text("done"))
	}
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"), flags...)
	preset := a.configure(up, "todo")

	posts := make([]compatSeen, loadSessions)
	follows := make([]compatSeen, loadSessions)
	var wg sync.WaitGroup
	for i := range loadSessions {
		wg.Go(func() {
			posts[i] = a.readCompat(http.MethodPost, "/api/v1/chat", hostileBody(preset, "", strconv.Quote(label("run", i)), "", ""))
		})
	}
	// A reader follows each session as soon as its chat names it.
	sessions := make([]string, loadSessions)
	testkit.Eventually(t, "every chat to reach the model", bootTimeout, func() bool { return chatCalls(up) == loadSessions })
	testkit.Eventually(t, "every chat's session in the list", bootTimeout, func() bool { return len(a.activity()) == loadSessions })
	n := 0
	for id := range a.activity() {
		sessions[n] = id
		n++
	}
	for i, id := range sessions {
		wg.Go(func() { follows[i] = a.readCompat(http.MethodGet, "/api/v1/sessions/"+id+"/events?offset=0", nil) })
	}

	a.signal(syscall.SIGTERM)
	testkit.Eventually(t, "A not ready", bootTimeout, func() bool {
		code, _ := a.do(http.MethodGet, "/readyz", nil)
		return code == http.StatusServiceUnavailable
	})
	queued := make([]string, loadQueued)
	for i := range loadQueued {
		code, body := a.do(http.MethodPost, "/api/v1/chat", json.RawMessage(hostileBody(preset, "", strconv.Quote(label("late", i)), "", "")))
		if code != http.StatusAccepted {
			t.Fatalf("a message sent during the drain = %d %s, want 202", code, body)
		}
		var q struct {
			Session string `json:"sessionId"`
			Status  string `json:"status"`
		}
		if err := json.Unmarshal(body, &q); err != nil || q.Session == "" || q.Status != "pending" {
			t.Fatalf("receipt %s: %v", body, err)
		}
		queued[i] = q.Session
	}

	// The window closes: a request to the old routes then has its connection
	// dropped, as when the old server's process exited (never a 5xx), and the
	// hundred streams end because their ctx is cancelled.
	testkit.Eventually(t, "the probe window to close", bootTimeout, func() bool {
		resp, err := a.http.Do(a.request(http.MethodGet, "/api/v1/models", nil))
		if err != nil {
			return true
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 500 {
			t.Errorf("a request during the drain answered %d", resp.StatusCode)
		}
		return false
	})
	wg.Wait()
	for i, s := range append(posts, follows...) {
		if s.err != nil {
			t.Fatalf("stream %d: %v", i, s.err)
		}
		if s.code != http.StatusOK {
			t.Fatalf("stream %d answered %d", i, s.code)
		}
		if s.terminal() != "" {
			t.Fatalf("stream %d was cut by the drain and ended with %s, a run it never saw end: %v", i, s.terminal(), s.frames)
		}
	}

	gate.Release()
	if code := exitCode(t, a, bootTimeout*2); code != 0 || !strings.Contains(a.logs(), "stopped: drained") {
		t.Fatalf("A left with code %d, not drained:\n%s", code, a.logs())
	}

	b := startServer(t, "B", dsn, filepath.Join(dir, "b"), flags...)
	all := append(append([]string{}, sessions...), queued...)
	testkit.Eventually(t, "every run finished on the next server", bootTimeout*2, func() bool {
		act := b.activity()
		for _, id := range all {
			x, ok := act[id]
			if !ok || x.Running || x.ActiveRun != nil || x.LatestRun == nil || x.LatestRun.Status != "succeeded" {
				return false
			}
		}
		return true
	})
	want := map[bool]string{true: "user assistant tool assistant", false: "user assistant"}
	for k, id := range all {
		h := b.history(id)
		if got := roles(h); got != want[k < loadSessions] || h[len(h)-1].text() != "done" {
			t.Fatalf("session %s: history roles %q, last text %q", id, roles(h), h[len(h)-1].text())
		}
	}
	if n := chatCalls(up); n != 2*loadSessions+loadQueued {
		t.Fatalf("the model was called %d times, want %d: a tool round and a reply for each chat, one reply for each queued message", n, 2*loadSessions+loadQueued)
	}
	asked := map[string]int{}
	for _, r := range up.Requests() {
		for _, prefix := range []string{"run", "late"} {
			for i := range max(loadSessions, loadQueued) {
				if l := label(prefix, i); strings.Contains(string(r.Body), l) {
					asked[l]++
				}
			}
		}
	}
	for i := range loadSessions {
		if asked[label("run", i)] != 2 {
			t.Fatalf("%s reached the model %d times, want 2", label("run", i), asked[label("run", i)])
		}
	}
	for i := range loadQueued {
		if asked[label("late", i)] != 1 {
			t.Fatalf("%s reached the model %d times, want once", label("late", i), asked[label("late", i)])
		}
	}
}
