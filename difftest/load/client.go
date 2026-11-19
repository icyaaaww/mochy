package load

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// client is shared by every conversation; one connection per stream.
var client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 256, MaxConnsPerHost: 0}}

// Result is one measured turn.
type Result struct {
	Conv, Index int
	Tool        bool
	Session     string
	Latency     time.Duration // send to RUN_FINISHED
	FirstFrame  time.Duration // send to the first SSE data line
	Finished    time.Time     // when RUN_FINISHED was read
	Err         string        // empty, http_<status>, conn, RUN_ERROR:<code>, eof
}

// chatBody is the old-protocol POST /v1/chat body: an agent-mode message
// offering the runner tool group, in a new conversation or in session. A
// computer turn also offers the agent group, and machine mounts that
// computer on the request.
func chatBody(run, session, text string, computer bool, machine string) map[string]any {
	tools := []any{"runner"}
	if computer {
		tools = []any{"runner", "agent"}
	}
	b := map[string]any{"runId": run,
		"messages": []any{userMessage(text)},
		"forwardedProps": map[string]any{"model": model, "mode": "agent",
			"agent_config": map[string]any{"tools": tools}}}
	if machine != "" {
		b["machineId"] = machine
	}
	if session != "" {
		b["sessionId"] = session
	}
	return b
}

// userMessage is one user text message as the old protocol's POSTs carry it.
func userMessage(text string) map[string]any {
	return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}
}

// sendTurn posts one turn and reads its stream to the end.
func sendTurn(ctx context.Context, p *proc, run, session string, t Turn) Result {
	r := Result{Conv: t.Conv, Index: t.Index, Tool: t.Tool, Session: session}
	raw, _ := json.Marshal(chatBody(run, session, t.Text, t.Computer, t.Machine))
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.api+"/v1/chat", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	p.auth(req)
	sent := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		r.Err = "conn"
		return r
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		r.Err = fmt.Sprintf("http_%d", resp.StatusCode)
		return r
	}
	r.Err = "eof"
	_ = readSSE(resp.Body, func(data []byte) bool {
		if r.FirstFrame == 0 {
			r.FirstFrame = time.Since(sent)
		}
		var ev struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			Code      string `json:"code"`
		}
		_ = json.Unmarshal(data, &ev)
		switch ev.Type {
		case "RUN_STARTED":
			if ev.SessionID != "" {
				r.Session = ev.SessionID
			}
		case "RUN_FINISHED":
			r.Finished = time.Now()
			r.Latency, r.Err = r.Finished.Sub(sent), ""
			return false
		case "RUN_ERROR":
			r.Err = "RUN_ERROR:" + ev.Code
			return false
		}
		return true
	})
	return r
}

// readSSE calls fn with each event's data (multi-line data joined by \n)
// until fn returns false or the body ends.
func readSSE(body io.Reader, fn func(data []byte) bool) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var data []string
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if len(data) > 0 && !fn([]byte(strings.Join(data, "\n"))) {
				return nil
			}
			data = data[:0]
			continue
		}
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(v, " "))
		}
	}
	if len(data) > 0 {
		fn([]byte(strings.Join(data, "\n")))
	}
	return sc.Err()
}
