package launch

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// Reply is fakeup.Reply as the driver sends it (durations in ms).
type Reply struct {
	Text         string        `json:"text"`
	Reasoning    string        `json:"reasoning"`
	Calls        []fakeup.Call `json:"calls"`
	DelayMS      int           `json:"delay_ms"`
	Chunks       int           `json:"chunks"`
	Gate         string        `json:"gate"`
	GateAt       int           `json:"gate_at"`
	FinishReason string        `json:"finish_reason"`
}

// Control is the launcher's endpoint the driver scripts the upstream with:
//
//	POST /push     {"lane": L, "replies": [Reply...]}
//	POST /release  {"gate": G}
//	GET  /reached?gate=G   200 once a reply holds at G, else 409
//	GET  /requests?lane=L  the recorded chat requests of lane
//	GET  /egress           the requests the servers sent out (see Egress)
type Control struct {
	Up      *fakeup.Server
	Egress  *Egress // nil: GET /egress is 404
	srv     *http.Server
	ln      net.Listener
	cluster atomic.Pointer[Cluster]
}

// StartControl serves c on a loopback port.
func StartControl(up *fakeup.Server, eg *Egress) (*Control, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &Control{Up: up, Egress: eg, ln: ln}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", c.push)
	mux.HandleFunc("POST /release", c.release)
	mux.HandleFunc("GET /reached", c.reached)
	mux.HandleFunc("GET /requests", c.requests)
	mux.HandleFunc("GET /egress", c.egress)
	mux.HandleFunc("GET /instances", c.instances)
	mux.HandleFunc("POST /signal", c.signal)
	mux.HandleFunc("POST /restart", c.restart)
	c.srv = &http.Server{Handler: mux}
	go c.srv.Serve(ln)
	return c, nil
}

// URL is the control base URL.
func (c *Control) URL() string { return "http://" + c.ln.Addr().String() }

// Close stops the endpoint.
func (c *Control) Close() { _ = c.srv.Close() }

func (c *Control) push(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Lane    string  `json:"lane"`
		Replies []Reply `json:"replies"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Lane == "" {
		http.Error(w, "want {lane, replies}", http.StatusBadRequest)
		return
	}
	out := make([]fakeup.Reply, 0, len(body.Replies))
	for _, x := range body.Replies {
		out = append(out, x.reply())
	}
	c.Up.Push(body.Lane, out...)
	w.WriteHeader(http.StatusNoContent)
}

func (x Reply) reply() fakeup.Reply {
	return fakeup.Reply{Text: x.Text, Reasoning: x.Reasoning, Calls: x.Calls, Delay: time.Duration(x.DelayMS) * time.Millisecond,
		Chunks: x.Chunks, Gate: x.Gate, GateAt: x.GateAt, FinishReason: x.FinishReason}
}

func (c *Control) release(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Gate string `json:"gate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "want {gate}", http.StatusBadRequest)
		return
	}
	if err := c.Up.Release(body.Gate); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, fakeup.ErrUnknownGate) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) reached(w http.ResponseWriter, r *http.Request) {
	ch, err := c.Up.Reached(r.URL.Query().Get("gate"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	select {
	case <-ch:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusConflict)
	}
}

func (c *Control) requests(w http.ResponseWriter, r *http.Request) {
	lane := r.URL.Query().Get("lane")
	out := []fakeup.Request{}
	for _, q := range c.Up.Requests() {
		if lane == "" || q.Lane == lane {
			out = append(out, q)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (c *Control) egress(w http.ResponseWriter, _ *http.Request) {
	if c.Egress == nil {
		http.Error(w, "no egress", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c.Egress.Requests())
}
