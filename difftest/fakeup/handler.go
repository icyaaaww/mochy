package fakeup

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type wireCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []wireCall      `json:"tool_calls"`
	ToolCallID string          `json:"tool_call_id"`
}

type wireTool struct {
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type wireRequest struct {
	User     string        `json:"user"`
	Model    string        `json:"model"`
	Stream   bool          `json:"stream"`
	Messages []wireMessage `json:"messages"`
	Tools    []wireTool    `json:"tools"`
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
		writeJSON(w, http.StatusOK, map[string]any{"object": "list",
			"data": []map[string]any{{"id": s.model, "object": "model", "owned_by": "fakeup"}}})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
		s.serveChat(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveChat(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	raw, err := io.ReadAll(r.Body)
	var req wireRequest
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("bad request: "+err.Error()))
		return
	}
	msgs := comparable(req.Messages)
	lane := laneOf(msgs)
	reply, n, ok := s.take(lane, lastSessionID(msgs))
	rec := Request{Lane: lane, Model: req.Model, Messages: msgs, Tools: tools(req.Tools), Status: http.StatusOK, Received: received,
		User: req.User, Key: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")}
	switch {
	case !ok:
		rec.Status = http.StatusInternalServerError
	case reply.Status != 0:
		rec.Status = reply.Status
	}
	s.mu.Lock()
	id := len(s.reqs)
	s.reqs = append(s.reqs, rec)
	s.mu.Unlock()
	if rec.Status != http.StatusOK {
		s.fail(w, r, rec.Status, lane, n, ok, reply)
		return
	}
	if reply.Delay > 0 {
		select {
		case <-time.After(reply.Delay):
		case <-r.Context().Done():
			return
		}
	}
	for i, c := range reply.Calls {
		// Shared scripts use the old name. Match the declaration of the
		// server under test, including load runs against the previous server.
		if c.Name == "TodoWrite" {
			for _, def := range rec.Tools {
				if def.Name == "update_plan" {
					reply.Calls[i].Name = def.Name
					break
				}
			}
		}
		if c.ID == "" {
			reply.Calls[i].ID = fmt.Sprintf("call_%s_%d_%d", lane, n, i)
		}
	}
	if !req.Stream {
		s.whole(w, r, reply, id)
		return
	}
	s.stream(w, r, reply, id)
}

// fail answers with an error status: a scripted reply's own, after its gate
// and with its Retry-After, or the 500 of a lane that ran out. A client that
// went away while the gate held gets nothing.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, lane string, n int, scripted bool, reply Reply) {
	msg := fmt.Sprintf("fakeup: lane %q has no reply %d", lane, n)
	if scripted {
		if !s.hold(r, reply.Gate) {
			return
		}
		if reply.RetryAfter != "" {
			w.Header().Set("Retry-After", reply.RetryAfter)
		}
		msg = fmt.Sprintf("fakeup: lane %q reply %d answers %d", lane, n, status)
	}
	writeJSON(w, status, errorBody(msg))
}

// take pops the next reply of lane. A side call (no lane) always gets the
// default; a lane that ran out reports false. A call's arguments may name
// {{last_session}}: the session id of the newest exec_command result in the
// request, which is what a model reads from that result, when the script
// did not set the name itself.
func (s *Server) take(lane, lastSession string) (Reply, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if lane == "" {
		return Reply{Text: DefaultText}, 0, true
	}
	n := s.used[lane]
	q := s.lanes[lane]
	if n >= len(q) {
		return Reply{}, n, false
	}
	s.used[lane] = n + 1
	r := q[n]
	r.Calls = append([]Call(nil), r.Calls...)
	for i, c := range r.Calls {
		r.Calls[i].Args = varRE.ReplaceAllStringFunc(c.Args, func(m string) string {
			name := varRE.FindStringSubmatch(m)[1]
			if v, ok := s.vars[name]; ok {
				return v
			}
			if name == LastSession {
				return lastSession
			}
			return m
		})
	}
	return r, n, true
}

// LastSession is the argument placeholder a scripted call uses to name the
// session of the newest exec_command result in the request.
const LastSession = "last_session"

var sessionRE = regexp.MustCompile(`session ID ([A-Za-z0-9_-]+)`)

// lastSessionID is the id in the newest tool result that names a session,
// or "".
func lastSessionID(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "tool" {
			continue
		}
		if m := sessionRE.FindStringSubmatch(msgs[i].Text); m != nil {
			return m[1]
		}
	}
	return ""
}

func laneOf(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" && m.Role != "tool" {
			continue
		}
		if found := laneRE.FindAllStringSubmatch(m.Text, -1); len(found) > 0 {
			return found[len(found)-1][1]
		}
	}
	return ""
}
