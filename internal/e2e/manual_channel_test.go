//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// oldFrame is one event of an old-route chat stream.
type oldFrame struct {
	Type, Name, Delta string
	Value             json.RawMessage
}

// oldFrames is one old-route chat stream's events.
type oldFrames []oldFrame

// oldChat posts body to the old chat route and reads its stream to the
// terminal frame.
func (c *client) oldChat(body map[string]any) oldFrames {
	c.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	req := c.request(http.MethodPost, "/api/v1/chat", nil)
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.ContentLength = int64(len(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		c.t.Fatalf("POST /api/v1/chat = %d: %s", resp.StatusCode, b)
	}
	var out oldFrames
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Type, Name, Delta string
			Value             json.RawMessage
			Event             struct {
				Type, Name, Delta string
				Value             json.RawMessage
			} `json:"event"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			c.t.Fatalf("frame %.200q: %v", line, err)
		}
		f := oldFrame{Type: ev.Type, Name: ev.Name, Delta: ev.Delta, Value: ev.Value}
		if ev.Event.Type != "" {
			f = oldFrame{Type: ev.Event.Type, Name: ev.Event.Name, Delta: ev.Event.Delta, Value: ev.Event.Value}
		}
		out = append(out, f)
		if f.Type == "RUN_FINISHED" || f.Type == "RUN_ERROR" {
			return out
		}
	}
	c.t.Fatalf("the chat stream ended without a terminal frame after %v", out)
	return nil
}

// text is the stream's text deltas joined.
func (f oldFrames) text() string {
	var b strings.Builder
	for _, e := range f {
		if e.Type == "TEXT_MESSAGE_CONTENT" {
			b.WriteString(e.Delta)
		}
	}
	return b.String()
}

// A user who switches channels by hand: the run spends its only channel,
// stops with channel_failed (run_stopped before RUN_ERROR) and does not
// move on by itself. A continue that switches to the second channel serves
// there, and because the switch is the user's, their next message stays on
// that channel. With the switch turned off again, the next run starts from
// the top of the chain. The continue is admitted by the process that did
// not hold the stopped run.
func TestManualStopContinueOverHTTP(t *testing.T) {
	t.Parallel()
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	first, second := fakeoai.New(t), fakeoai.New(t)
	holder := startServer(t, "holder", dsn, filepath.Join(dir, "holder"))
	via := startServer(t, "via", dsn, filepath.Join(dir, "via"))
	t.Cleanup(func() { via.signal(syscall.SIGCONT) })
	preset, firstKey, secondKey := holder.configureTwo(first, second)
	holder.call(http.MethodPut, "/api/v1/preferences", map[string]any{"manual_channel_switch": true}, http.StatusOK, nil)

	// The first channel's stored key no longer opens: the call gives the
	// channel up without a round trip, which is a spent channel at once.
	db, err := pg.Open(t.Context(), dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var original []byte
	err = db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		return query.Of(tx).QueryRow(`SELECT key_payload FROM model_channels WHERE id = ?`, firstKey).Scan(&original)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			_, err := query.Of(tx).Exec(`UPDATE model_channels SET key_payload = ? WHERE id = ?`, original, firstKey)
			return err
		})
	})
	err = db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE model_channels SET key_payload = ? WHERE id = ?`, []byte("broken"), firstKey)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// The via process is frozen while the run is admitted, so the holder
	// runs it; it is let go once the run has stopped.
	via.signal(syscall.SIGSTOP)
	stopped := holder.oldChat(map[string]any{"runId": key(), "messages": []any{map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": "go"}}}},
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}})
	via.signal(syscall.SIGCONT)
	if end := stopped[len(stopped)-1].Type; end != "RUN_ERROR" {
		t.Fatalf("the run ended with %s, want RUN_ERROR", end)
	}
	stopAt := -1
	for i, f := range stopped {
		if f.Type == "CUSTOM" && f.Name == "run_stopped" {
			stopAt = i
			var v struct {
				Kind       string `json:"kind"`
				ProviderID string `json:"provider_id"`
			}
			if err := json.Unmarshal(f.Value, &v); err != nil {
				t.Fatalf("run_stopped %s: %v", f.Value, err)
			}
			if v.Kind != "channel_failed" || v.ProviderID != firstKey {
				t.Fatalf("run_stopped = %+v", v)
			}
		}
	}
	if stopAt < 0 || stopAt != len(stopped)-2 {
		t.Fatalf("run_stopped at %d of %d: %v", stopAt, len(stopped), stopped)
	}
	var list struct {
		Trees map[string]struct {
			Branches []listed `json:"branches"`
		} `json:"trees"`
	}
	holder.call(http.MethodGet, "/api/activity/list", nil, http.StatusOK, &list)
	var branch, tree string
	for id, tr := range list.Trees {
		for _, b := range tr.Branches {
			branch, tree = b.Branch, id
		}
	}
	if branch == "" {
		t.Fatal("the stopped run's branch is not listed")
	}
	if n := len(first.ChatRequests()); n != 0 {
		t.Fatalf("the broken channel was called %d times, want none", n)
	}

	// The user switches to the second channel on the other process, which
	// continues the branch there.
	second.Enqueue(fakeoai.Text("from the second"))
	switched := via.oldChat(map[string]any{"runId": key(), "sessionId": branch, "continue": true,
		"switchChannel": true, "channel": secondKey,
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}})
	if end := switched[len(switched)-1]; end.Type != "RUN_FINISHED" || switched.text() != "from the second" {
		t.Fatalf("the switched continue ended with %s, text %q", end.Type, switched.text())
	}
	if n := len(second.ChatRequests()); n != 1 {
		t.Fatalf("the second channel was called %d times, want once", n)
	}

	// The user chose this channel: their next message stays on it.
	second.Enqueue(fakeoai.Text("still the second"))
	next := via.oldChat(map[string]any{"runId": key(), "threadId": tree, "sessionId": branch,
		"messages": []any{map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "more"}}}},
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}})
	if end := next[len(next)-1]; end.Type != "RUN_FINISHED" || next.text() != "still the second" {
		t.Fatalf("the next run ended with %s, text %q", end.Type, next.text())
	}
	if n := len(second.ChatRequests()); n != 2 {
		t.Fatalf("the second channel was called %d times, want twice", n)
	}
	if n := len(first.ChatRequests()); n != 0 {
		t.Fatalf("the first channel was called %d times while switched away", n)
	}

	// Switching by hand off again, default stickiness keeps the branch on the
	// recently served non-primary channel within its cache TTL; turning
	// stickiness off makes the next run start from the top once its key is
	// restored.
	if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE model_channels SET key_payload = ? WHERE id = ?`, original, firstKey)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	via.call(http.MethodPut, "/api/v1/preferences", map[string]any{"manual_channel_switch": false}, http.StatusOK, nil)
	second.Enqueue(fakeoai.Text("sticky second"))
	sticky := via.oldChat(map[string]any{"runId": key(), "threadId": tree, "sessionId": branch,
		"messages": []any{map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "sticky"}}}},
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}})
	if end := sticky[len(sticky)-1]; end.Type != "RUN_FINISHED" || sticky.text() != "sticky second" {
		t.Fatalf("the sticky automatic run ended with %s, text %q", end.Type, sticky.text())
	}
	if n := len(second.ChatRequests()); n != 3 {
		t.Fatalf("the second channel was called %d times, want three times", n)
	}
	if n := len(first.ChatRequests()); n != 0 {
		t.Fatalf("the first channel was called %d times during sticky window, want none", n)
	}

	via.call(http.MethodPut, "/api/v1/routing-policy", map[string]any{"sticky_ttl_sec": 0}, http.StatusOK, nil)
	first.Enqueue(fakeoai.Text("from the top"))
	auto := via.oldChat(map[string]any{"runId": key(), "threadId": tree, "sessionId": branch,
		"messages": []any{map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "auto"}}}},
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}})
	if end := auto[len(auto)-1]; end.Type != "RUN_FINISHED" || auto.text() != "from the top" {
		t.Fatalf("the automatic run ended with %s, text %q", end.Type, auto.text())
	}
	if n := len(first.ChatRequests()); n != 1 {
		t.Fatalf("the first channel was called %d times, want once", n)
	}
}
