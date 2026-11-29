//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// event is one SSE frame carrying an AG-UI event. e2e sees the wire only,
// so it decodes the fields it checks itself instead of importing runevent.
type event struct {
	ID    string // "gen.offset"; empty on frames that do not move the cursor
	Type  string `json:"type"`
	Name  string `json:"name"`
	Delta string `json:"delta"`
	Code  string `json:"code"`
	Value json.RawMessage
	Raw   string
}

// roundReset reports whether e is round_reset and from which round.
func (e event) roundReset() (int, bool) {
	if e.Type != "CUSTOM" || e.Name != "round_reset" {
		return 0, false
	}
	var v struct {
		Round int `json:"round"`
	}
	_ = json.Unmarshal(e.Value, &v)
	return v.Round, true
}

func (e event) terminal() bool { return e.Type == "RUN_FINISHED" || e.Type == "RUN_ERROR" }

// stream is one open GET /api/executions/{id}/events.
type stream struct {
	cancel context.CancelFunc
	events chan event
	errc   chan error
}

// follow opens the event stream of exec from lastID ("" for the start).
func (c *client) follow(exec, lastID string) *stream {
	c.t.Helper()
	s, code := c.tryFollow(exec, lastID)
	if s == nil {
		c.t.Fatalf("follow %s = %d", exec, code)
	}
	return s
}

// tryFollow is follow that reports a refused open as its status, with a nil
// stream, instead of failing the test.
func (c *client) tryFollow(exec, lastID string) (*stream, int) {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := c.request(http.MethodGet, "/api/executions/"+exec+"/events", nil).WithContext(ctx)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		cancel()
		c.t.Fatalf("follow %s: %v", exec, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return nil, resp.StatusCode
	}
	s := &stream{cancel: cancel, events: make(chan event, 1024), errc: make(chan error, 1)}
	c.t.Cleanup(s.close)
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
					var v struct {
						Value json.RawMessage `json:"value"`
					}
					_ = json.Unmarshal([]byte(raw), &e)
					_ = json.Unmarshal([]byte(raw), &v)
					e.Value = v.Value
					s.events <- e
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
	return s, http.StatusOK
}

func (s *stream) close() { s.cancel() }

// runTimeout bounds one run end to end.
const runTimeout = 2 * time.Minute

// next returns the next event, or ok=false when the stream ended.
func (s *stream) next(t interface {
	Helper()
	Fatalf(string, ...any)
}) (event, bool) {
	t.Helper()
	select {
	case e, ok := <-s.events:
		return e, ok
	case <-time.After(runTimeout):
		t.Fatalf("no event within %v", runTimeout)
		return event{}, false
	}
}

// drain reads s until its terminal event (done), or until the stream ends
// without one, as it does when the server loses its store; it fails t when
// neither has happened by deadline.
func (s *stream) drain(t interface {
	Helper()
	Fatalf(string, ...any)
}, deadline time.Time) (es []event, done bool) {
	t.Helper()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				return es, false
			}
			es = append(es, e)
			if e.terminal() {
				return es, true
			}
		case <-timer.C:
			t.Fatalf("no terminal event by the deadline; got %s", types(es))
		}
	}
}

// toEndBy is drain for a stream that must reach its terminal event.
func (s *stream) toEndBy(t interface {
	Helper()
	Fatalf(string, ...any)
}, deadline time.Time) []event {
	t.Helper()
	es, done := s.drain(t, deadline)
	if !done {
		t.Fatalf("stream ended before the terminal event; got %s", types(es))
	}
	return es
}

// until reads events up to and including the first that stop accepts;
// it fails t when the stream ends first.
func (s *stream) until(t interface {
	Helper()
	Fatalf(string, ...any)
}, stop func(event) bool) []event {
	t.Helper()
	var out []event
	for {
		e, ok := s.next(t)
		if !ok {
			t.Fatalf("stream ended before the awaited event; got %s", types(out))
		}
		out = append(out, e)
		if stop(e) {
			return out
		}
	}
}

// toEnd reads to the terminal event.
func (s *stream) toEnd(t interface {
	Helper()
	Fatalf(string, ...any)
}) []event {
	t.Helper()
	return s.until(t, event.terminal)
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

// visible is what a client keeps of es: round_reset(r) withdraws every
// event shown from round r on. The wire carries no round numbers, so the
// client counts them: a reset names the round it restarts at, and a round
// ends with its tool results, so the next text or tool call after a result
// opens the next round. The protocol frame and the resets themselves are
// dropped.
func visible(es []event) []event {
	type shown struct {
		round int
		event event
	}
	var kept []shown
	round, afterResult := 0, false
	for _, e := range es {
		if r, ok := e.roundReset(); ok {
			keep := kept[:0]
			for _, k := range kept {
				if k.round < r {
					keep = append(keep, k)
				}
			}
			kept, round, afterResult = keep, r, false
			continue
		}
		if e.Type == "CUSTOM" && e.Name == "protocol" {
			continue
		}
		switch e.Type {
		case "TOOL_CALL_RESULT":
			afterResult = true
		case "TEXT_MESSAGE_START", "TOOL_CALL_START":
			if afterResult {
				round, afterResult = round+1, false
			}
		}
		kept = append(kept, shown{round, e})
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
