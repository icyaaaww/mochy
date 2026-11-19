package fakeoai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// isChat is the one route that serves a scripted reply.
func isChat(method, path string) bool {
	return method == http.MethodPost && strings.HasSuffix(path, "/chat/completions")
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	s.mu.Unlock()

	switch {
	case isChat(r.Method, r.URL.Path):
		s.serveChat(w, r, body)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
		s.serveModels(w)
	default:
		writeError(w, Fail(http.StatusNotFound, "fakeoai: no route for "+r.Method+" "+r.URL.Path))
	}
}

// next takes the next scripted reply and its 1-based sequence number.
func (s *Server) next() (Reply, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.served >= len(s.script) {
		return Reply{}, 0, false
	}
	s.served++
	return s.script[s.served-1], s.served, true
}

func (s *Server) serveChat(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, Fail(http.StatusBadRequest, "fakeoai: bad request body: "+err.Error()))
		return
	}
	reply, n, ok := s.next()
	if !ok {
		writeError(w, Fail(http.StatusInternalServerError, "fakeoai: script exhausted"))
		return
	}
	model := reply.Model
	if model == "" {
		model = req.Model
	}
	id := fmt.Sprintf("chatcmpl-fake-%d", n)
	if reply.Status != 0 || !req.Stream {
		if reply.Hold != nil && !reply.Hold.wait(r.Context().Done(), s.done) {
			return
		}
		if reply.Status != 0 {
			writeError(w, reply)
			return
		}
		writeJSON(w, http.StatusOK, completion(reply, id, model))
		return
	}
	s.stream(w, r, reply, chunks(reply, id, model))
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, reply Reply, cs []wireCompletion) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	cut := min(reply.CutAfter, len(cs))
	for i := 0; i <= len(cs); i++ {
		if reply.Hold != nil && reply.HoldBefore == i && !reply.Hold.wait(r.Context().Done(), s.done) {
			return
		}
		if reply.Inject != "" && reply.InjectBefore == i {
			writeEvent(w, flusher, reply.Inject)
		}
		if reply.CutAfter > 0 && i == cut {
			// Aborting the handler drops the connection without a terminating chunk.
			panic(http.ErrAbortHandler)
		}
		if i == len(cs) {
			break
		}
		b, _ := json.Marshal(cs[i])
		writeEvent(w, flusher, string(b))
	}
	writeEvent(w, flusher, "[DONE]")
}

func writeEvent(w http.ResponseWriter, flusher http.Flusher, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	flusher.Flush()
}

func (s *Server) serveModels(w http.ResponseWriter) {
	s.mu.Lock()
	ids, modelErr := s.models, s.modelErr
	s.mu.Unlock()
	if modelErr != nil {
		writeError(w, *modelErr)
		return
	}
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	list := struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}{Object: "list", Data: []model{}}
	for _, id := range ids {
		list.Data = append(list.Data, model{ID: id, Object: "model", Created: created, OwnedBy: "fakeoai"})
	}
	writeJSON(w, http.StatusOK, list)
}

func writeError(w http.ResponseWriter, r Reply) {
	var e wireError
	e.Error.Message = r.ErrorMessage
	e.Error.Type = "invalid_request_error"
	if r.Status >= 500 {
		e.Error.Type = "server_error"
	}
	if r.RetryAfter != "" {
		w.Header().Set("Retry-After", r.RetryAfter)
	}
	writeJSON(w, r.Status, e)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
