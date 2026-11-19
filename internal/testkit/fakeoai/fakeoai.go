// Package fakeoai is a scripted OpenAI-compatible upstream for tests.
//
// A Server answers POST .../chat/completions with the queued Replies in
// order, one per request, and GET .../models with the configured model list.
// Every request is recorded with its headers and body before it is answered.
// When the script runs out, the server answers 500 so a test sees the extra
// call instead of hanging. archtest allows only tests to import this package.
package fakeoai

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Request is one request the server received.
type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// Server is the fake upstream. Its methods are safe for concurrent use.
type Server struct {
	srv  *httptest.Server
	done chan struct{}

	mu       sync.Mutex
	script   []Reply
	served   int
	models   []string
	modelErr *Reply
	requests []Request
}

// New starts a server answering with replies in order and stops it when the
// test ends. Gates still held at that point are abandoned.
func New(tb testing.TB, replies ...Reply) *Server {
	tb.Helper()
	s := &Server{done: make(chan struct{}), script: append([]Reply(nil), replies...)}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serveHTTP))
	tb.Cleanup(s.Close)
	return s
}

// URL is the base URL to configure as the client's base URL; it ends in /v1.
func (s *Server) URL() string { return s.srv.URL + "/v1" }

// Client returns an HTTP client wired to the server.
func (s *Server) Client() *http.Client { return s.srv.Client() }

// Close abandons held gates and stops the server. It is safe to call twice.
func (s *Server) Close() {
	s.mu.Lock()
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	s.mu.Unlock()
	s.srv.Close()
}

// Enqueue appends replies to the script.
func (s *Server) Enqueue(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.script = append(s.script, replies...)
}

// Pending is the number of scripted replies not yet served.
func (s *Server) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.script) - s.served
}

// SetModels sets the model IDs /models lists, clearing any SetModelsError.
func (s *Server) SetModels(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models, s.modelErr = append([]string(nil), ids...), nil
}

// SetModelsError makes /models answer with the error reply r until SetModels.
func (s *Server) SetModelsError(r Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modelErr = &r
}

// Requests returns copies of every request received so far, in arrival order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.requests))
	for i, r := range s.requests {
		out[i] = Request{Method: r.Method, Path: r.Path, Header: r.Header.Clone(), Body: bytes.Clone(r.Body)}
	}
	return out
}

// ChatRequests is Requests without the calls that take no scripted reply
// (the model list).
func (s *Server) ChatRequests() []Request {
	var out []Request
	for _, r := range s.Requests() {
		if isChat(r.Method, r.Path) {
			out = append(out, r)
		}
	}
	return out
}
