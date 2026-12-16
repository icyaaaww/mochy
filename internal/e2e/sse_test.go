//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// event is one SSE frame of the native stream (GET
// /api/branches/{id}/events in profile 3, AG-UI 1.0), as the web client
// reads it. e2e sees the wire only, so it decodes the fields it checks
// itself; the server's CUSTOM events lose their mochy. prefix.
type event struct {
	ID         string                     // "gen.offset"; empty on frames that do not move the cursor
	Type       string                     `json:"type"`
	Name       string                     `json:"name"`
	Delta      string                     `json:"delta"`
	Code       string                     `json:"code"`
	RunID      string                     `json:"runId"`
	Outcome    *struct{ Type string }     `json:"outcome"`
	MessageID  string                     `json:"messageId"`
	ToolCallID string                     `json:"toolCallId"`
	ParentID   string                     `json:"parentMessageId"`
	Value      json.RawMessage            `json:"value"`
	Metadata   map[string]json.RawMessage `json:"metadata"`
	Raw        string
	decodeErr  error
}

// discard reports whether e withdraws a round, and the message whose
// round it is.
func (e event) discard() (string, bool) {
	if e.Type != "CUSTOM" || e.Name != "round_discard" {
		return "", false
	}
	var v struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(e.Value, &v)
	return v.MessageID, true
}

// lostCursor reports whether e opens a resumed stream whose cursor no
// longer maps to the stream (another holder restarted its round): the
// server names the cursor it was given and no live one, then ends the
// stream, and a client follows the round in progress instead.
func (e event) lostCursor() bool {
	_, resumed := e.Metadata["mochy.resumeCursor"]
	_, live := e.Metadata["mochy.liveCursor"]
	return e.Type == "RUN_STARTED" && resumed && !live
}

func (e event) terminal() bool { return e.Type == "RUN_FINISHED" || e.Type == "RUN_ERROR" }

// Profile 3 also uses RUN_FINISHED for a user stop. Only success may
// omit the outcome.
func (e event) succeeded() bool {
	return e.Type == "RUN_FINISHED" && (e.Outcome == nil || e.Outcome.Type == "success")
}

func requireReply(t *testing.T, es []event, want string) {
	t.Helper()
	if end := es[len(es)-1]; !end.succeeded() || text(es) != want {
		t.Fatalf("stream ended with %s, text %q, want success with %q", end.Raw, text(es), want)
	}
}

// firstCursor is the id of the first event of es that moves the cursor.
func firstCursor(es []event) string {
	for _, e := range es {
		if e.ID != "" {
			return e.ID
		}
	}
	return ""
}

// stream is one open event stream of a run.
type stream struct {
	cancel context.CancelFunc
	events chan event
	errc   chan error
}

// follow opens the event stream of a's run from lastID ("" for the start).
func (c *client) follow(a admission, lastID string) *stream {
	c.t.Helper()
	s, err := c.dial(context.Background(), a, "", lastID)
	if err != nil {
		c.t.Fatalf("follow %s: %v", a.Run, err)
	}
	c.t.Cleanup(s.close)
	return s
}

// resume follows a's run from lastID as the web client does: a stream that
// ends before the run's terminal event is opened again from the last cursor
// it showed, and when the server reports that cursor lost, from the round
// in progress. An open the server refuses, or one to a server not up yet,
// is tried again.
func (c *client) resume(a admission, lastID string) *stream {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &stream{cancel: cancel, events: make(chan event, 1024), errc: make(chan error, 1)}
	c.t.Cleanup(s.close)
	go func() {
		defer close(s.events)
		defer close(s.errc)
		from, last := "", lastID
		for ctx.Err() == nil {
			in, err := c.dial(ctx, a, from, last)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(100 * time.Millisecond):
				}
				continue
			}
			lost := false
			for e := range in.events {
				if e.lostCursor() {
					lost = true
					break
				}
				if e.ID != "" {
					last = e.ID
				}
				select {
				case s.events <- e:
				case <-ctx.Done():
					in.close()
					return
				}
				if e.decodeErr != nil || e.terminal() {
					in.close()
					return
				}
			}
			in.close()
			from = ""
			if lost {
				from, last = "round", ""
			}
		}
	}()
	return s
}

// dial opens a's stream in profile 3 under ctx, from the round in progress
// when from is "round", else from lastID; an open that fails or that the
// server refuses is an error. The client keeps replay_end, the marker of
// where a resumed stream turns live, to itself; so does dial.
func (c *client) dial(ctx context.Context, a admission, from, lastID string) (*stream, error) {
	q := url.Values{"run": {a.Run}, "profile": {"3"}}
	if from != "" {
		q.Set("from", from)
	}
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.base+c.translatePath("/api/branches/"+url.PathEscape(a.Branch)+"/events")+"?"+q.Encode(), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	s := &stream{cancel: cancel, events: make(chan event, 1024), errc: make(chan error, 1)}
	go func() {
		defer resp.Body.Close()
		defer close(s.events)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		var id string
		var data []string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if len(data) > 0 {
					raw := strings.Join(data, "\n")
					e := event{ID: id, Raw: raw}
					if err := json.Unmarshal([]byte(raw), &e); err != nil {
						// A complete bad frame is a protocol error even on a resumable stream.
						e = event{Raw: raw, decodeErr: err}
					}
					e.Name = strings.TrimPrefix(e.Name, "mochy.")
					if e.Type != "CUSTOM" || e.Name != "replay_end" {
						select {
						case s.events <- e:
						case <-ctx.Done():
							s.errc <- ctx.Err()
							return
						}
					}
				}
				id, data = "", nil
			case strings.HasPrefix(line, "id: "):
				id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
		}
		s.errc <- sc.Err()
	}()
	return s, nil
}

func (s *stream) close() { s.cancel() }

// runTimeout bounds each wait for a specific event or the end of a run.
const runTimeout = 2 * time.Minute

// requireEOF checks a direct stream after its terminal event.
func (s *stream) requireEOF(t *testing.T) {
	t.Helper()
	select {
	case e, ok := <-s.events:
		if ok {
			t.Fatalf("the stream goes on after its end with %s", e.Raw)
		}
		if err := <-s.errc; err != nil {
			t.Fatalf("stream after terminal event: %v", err)
		}
	case <-time.After(runTimeout):
		t.Fatalf("stream still open %v after its terminal event", runTimeout)
	}
}

// untilBy bounds the whole wait, including streams that keep sending
// unrelated events without reaching the requested one.
func (s *stream) untilBy(t *testing.T, deadline time.Time, stop func(event) bool) []event {
	t.Helper()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	var es []event
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				t.Fatalf("stream ended before the awaited event; got %s: %v", types(es), <-s.errc)
			}
			if e.decodeErr != nil {
				t.Fatalf("invalid SSE frame %.200q: %v", e.Raw, e.decodeErr)
			}
			es = append(es, e)
			if stop(e) {
				return es
			}
		case <-timer.C:
			t.Fatalf("no awaited event by the deadline; got %s", types(es))
		}
	}
}

func (s *stream) toEndBy(t *testing.T, deadline time.Time) []event {
	t.Helper()
	return s.untilBy(t, deadline, event.terminal)
}

// until reads events up to and including the first that stop accepts.
func (s *stream) until(t *testing.T, stop func(event) bool) []event {
	t.Helper()
	return s.untilBy(t, time.Now().Add(runTimeout), stop)
}

func (s *stream) toEnd(t *testing.T) []event {
	t.Helper()
	return s.until(t, event.terminal)
}

func (s *stream) requireSuccess(t *testing.T) {
	t.Helper()
	es := s.toEnd(t)
	if end := es[len(es)-1]; !end.succeeded() {
		t.Fatalf("stream ended with %s, want success", end.Raw)
	}
}

func types(es []event) string {
	var b strings.Builder
	for i, e := range es {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(e.Type)
		if e.Name != "" {
			b.WriteString(":" + e.Name)
		}
	}
	return b.String()
}

// visible is what a client keeps of es: round_discard withdraws the round
// of the message it names, which is that message's text and reasoning, its
// tool calls and their results. The discards themselves are dropped.
func visible(es []event) []event {
	type shown struct {
		message string
		event   event
	}
	var kept []shown
	caller := map[string]string{} // tool call -> the message that made it
	span := ""                    // the message whose reasoning is open
	for _, e := range es {
		if m, ok := e.discard(); ok {
			kept = slices.DeleteFunc(kept, func(k shown) bool { return m != "" && k.message == m })
			continue
		}
		m := e.MessageID
		switch e.Type {
		case "REASONING_START":
			span = e.MessageID
		case "REASONING_MESSAGE_START", "REASONING_MESSAGE_CONTENT", "REASONING_MESSAGE_END":
			m = span
		case "TOOL_CALL_START":
			caller[e.ToolCallID] = e.ParentID
			m = e.ParentID
		case "TOOL_CALL_ARGS", "TOOL_CALL_END", "TOOL_CALL_RESULT":
			m = caller[e.ToolCallID]
		}
		kept = append(kept, shown{m, e})
	}
	out := make([]event, len(kept))
	for i, k := range kept {
		out[i] = k.event
	}
	return out
}

// text joins the TEXT_MESSAGE_CONTENT deltas a client keeps.
func text(es []event) string {
	var b strings.Builder
	for _, e := range visible(es) {
		if e.Type == "TEXT_MESSAGE_CONTENT" {
			b.WriteString(e.Delta)
		}
	}
	return b.String()
}
