package drive

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// stream records one SSE response.
type stream struct {
	mu      sync.Mutex
	frames  []scenario.SSEFrame
	ended   bool
	end     map[string]any // how it ended: status, and error text if any
	changed chan struct{}
	cancel  context.CancelFunc
}

func (s *stream) add(f scenario.SSEFrame) {
	s.mu.Lock()
	s.frames = append(s.frames, f)
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

func (s *stream) finish(end map[string]any) {
	s.mu.Lock()
	s.ended, s.end = true, end
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

// close cancels the request and keeps the frames through the first event
// of type through.
func (s *stream) close(through string) {
	s.cancel()
	s.await(10*time.Second, func(_ []scenario.SSEFrame, ended bool) any {
		if ended {
			return true
		}
		return nil
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.frames {
		if through != "" && eventType(f) == through {
			s.frames = s.frames[:i+1]
			break
		}
	}
}

// snapshot returns the frames so far.
func (s *stream) snapshot() []scenario.SSEFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]scenario.SSEFrame{}, s.frames...)
}

// await waits until cond holds on the frames or the stream end; it returns
// the value cond produced, or nil on timeout.
func (s *stream) await(timeout time.Duration, cond func([]scenario.SSEFrame, bool) any) any {
	deadline := time.After(timeout)
	for {
		s.mu.Lock()
		v, ch := cond(s.frames, s.ended), s.changed
		s.mu.Unlock()
		if v != nil {
			return v
		}
		select {
		case <-ch:
		case <-deadline:
			return nil
		}
	}
}

// openStream sends the request and reads frames in the background.
func openStream(method, url string, body any, auth func(*http.Request)) *stream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &stream{changed: make(chan struct{}), cancel: cancel}
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		s.finish(map[string]any{"error": err.Error()})
		return s
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	auth(req)
	go s.read(req)
	return s
}

func (s *stream) read(req *http.Request) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.finish(map[string]any{"error": "request failed"})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		s.finish(map[string]any{"status": resp.StatusCode, "body": decodeBody(raw)})
		return
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	offset := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			offset = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			s.add(scenario.SSEFrame{Offset: offset, Event: decodeBody([]byte(strings.TrimPrefix(line, "data: ")))})
		case line == "":
			offset = ""
		}
	}
	end := map[string]any{"status": resp.StatusCode}
	if err := sc.Err(); err != nil && req.Context().Err() == nil {
		end["error"] = "stream cut"
	}
	s.finish(end)
}

// decodeBody decodes JSON keeping numbers exact; anything else is text.
func decodeBody(raw []byte) any {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return strings.TrimSpace(string(raw))
	}
	return v
}

// eventType is the "type" of an SSE event.
func eventType(f scenario.SSEFrame) string {
	m, _ := f.Event.(map[string]any)
	t, _ := m["type"].(string)
	return t
}

// eventName is the "name" of a CUSTOM event.
func eventName(f scenario.SSEFrame) string {
	m, _ := f.Event.(map[string]any)
	n, _ := m["name"].(string)
	return n
}
