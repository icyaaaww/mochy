// Package fakeup is a scripted OpenAI-compatible upstream for the
// differential harness. Replies are queued per lane; a request's lane is the
// marker [[lane:NAME]] found in its newest user or tool message that carries
// one, so concurrent conversations (a parent and its sub-agent) each consume
// their own queue. A request with no marker is a side call: it gets
// DefaultText and is recorded with an empty lane.
package fakeup

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"
)

// DefaultText answers a side call that carries no lane marker.
const DefaultText = "ok (default reply)"

var (
	laneRE = regexp.MustCompile(`\[\[lane:([A-Za-z0-9_.-]+)\]\]`)
	varRE  = regexp.MustCompile(`\{\{([A-Za-z0-9_]+)\}\}`)
)

// Marker returns the text that routes a conversation to lane.
func Marker(lane string) string { return "[[lane:" + lane + "]]" }

// Call is one tool call of a reply.
type Call struct {
	ID   string // empty: a stable id derived from the lane and position
	Name string
	Args string // raw JSON arguments, sent as is
}

// Reply is one scripted model answer.
type Reply struct {
	Text      string
	Reasoning string // sent as one reasoning_content delta before the text
	Calls     []Call
	Delay     time.Duration // before the first chunk
	Chunks    int           // text chunks; 0 means 1
	// Interval paces a streamed reply: the wait before each content chunk
	// (text or tool call) after the first. With Delay as the time to first
	// token it fixes the model time; see Paced.
	Interval time.Duration
	// Gate holds the reply before chunk GateAt until released. A Status
	// reply holds before its error is written.
	Gate   string
	GateAt int
	// FinishReason is sent on the last chunk; empty means "stop", or
	// "tool_calls" when the reply has calls.
	FinishReason string
	Status       int // non-zero: answer with this HTTP error status instead
	// RetryAfter is sent verbatim as the Retry-After header of a Status
	// reply.
	RetryAfter string
	// CutAfter, when positive, drops the connection of a streamed reply
	// after that many content chunks (text or tool call; at most all of
	// them) without a finish chunk or [DONE].
	CutAfter int
	// Usage is the token report the reply carries; nil keeps the default.
	Usage *Usage
}

// Message is the comparable part of one upstream conversation message.
type Message struct {
	Role string `json:"role"`
	Text string `json:"text,omitempty"`
	// Images are the image_url parts' URLs, in order.
	Images     []string `json:"images,omitempty"`
	ToolCalls  []Call   `json:"tool_calls,omitempty"`
	ToolCallID string   `json:"tool_call_id,omitempty"`
}

// Tool is one tool definition a request offers the model.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Parameters is the JSON schema as sent; normalization sorts its keys.
	Parameters json.RawMessage `json:"parameters,omitempty"`
}

// Request is one recorded chat completion request.
type Request struct {
	Lane     string    `json:"lane"`
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	// Tools are the request's tool definitions, in the order sent.
	Tools  []Tool `json:"tools,omitempty"`
	Status int    `json:"status"`
	// User is the body's user field, the hash of the user a deployment
	// channel names upstream; Key is the bearer key the request carried.
	// Neither is part of a transcript.
	User string `json:"-"`
	Key  string `json:"-"`
	// Received is when the request was read; Sent is when each content
	// chunk (text or tool call) of the reply, or the whole reply, was
	// about to be written: after its pacing, before any client read it.
	// Sent's last entry less Received is the model time the reply really
	// took, which a pacing timer can overshoot (Paced is the planned one).
	// Neither is part of a transcript.
	Received time.Time   `json:"-"`
	Sent     []time.Time `json:"-"`
}

// ModelTime is the time from reading the request to sending the reply's
// last content chunk; 0 when nothing was sent.
func (r Request) ModelTime() time.Duration {
	if len(r.Sent) == 0 {
		return 0
	}
	return r.Sent[len(r.Sent)-1].Sub(r.Received)
}

// ErrUnknownGate means no reply named the gate.
var ErrUnknownGate = errors.New("fakeup: unknown gate")

// Server is a running upstream.
type Server struct {
	srv   *http.Server
	ln    net.Listener
	model string

	mu    sync.Mutex
	lanes map[string][]Reply
	used  map[string]int
	reqs  []Request
	gates map[string]*gate
	vars  map[string]string
}

// Start listens on a loopback port. model is what GET /v1/models lists.
func Start(model string) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, model: model, lanes: map[string][]Reply{}, used: map[string]int{}, gates: map[string]*gate{}, vars: map[string]string{}}
	s.srv = &http.Server{Handler: http.HandlerFunc(s.serveHTTP)}
	go s.srv.Serve(ln)
	return s, nil
}

// URL is the base URL a channel config points at (with /v1).
func (s *Server) URL() string { return "http://" + s.ln.Addr().String() + "/v1" }

// Close stops the server and releases every gate, so no handler hangs.
func (s *Server) Close() {
	s.mu.Lock()
	for _, g := range s.gates {
		g.release()
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
	_ = s.srv.Close()
}

// Push queues replies on lane and registers the gates they name.
func (s *Server) Push(lane string, replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range replies {
		if r.Gate != "" {
			s.gateLocked(r.Gate)
		}
	}
	s.lanes[lane] = append(s.lanes[lane], replies...)
}

// Set gives {{name}} a value. A call's Args are expanded when the reply is
// answered, so a script can name ids that exist only at run time.
func (s *Server) Set(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vars[name] = value
}

// Requests returns a copy of every recorded chat request in arrival order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Request(nil), s.reqs...)
	for i := range out {
		out[i].Sent = slices.Clone(out[i].Sent)
	}
	return out
}

// sent records that request i is writing a content chunk now.
func (s *Server) sent(i int) {
	now := time.Now()
	s.mu.Lock()
	s.reqs[i].Sent = append(s.reqs[i].Sent, now)
	s.mu.Unlock()
}
