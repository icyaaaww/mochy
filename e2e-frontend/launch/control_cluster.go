package launch

import (
	"encoding/json"
	"net/http"
	"syscall"
)

// SetCluster enables the instance endpoints for a multi-instance run:
//
//	GET  /instances                          {"names": [...], "hits": {name: n}, "ready": {name: bool}}
//	POST /signal   {"instance": I, "signal": "KILL"|"TERM"}  sent, not waited for
//	POST /restart  {"instance": I}           returns once I is healthy again
func (c *Control) SetCluster(cl *Cluster) { c.cluster.Store(cl) }

var signals = map[string]syscall.Signal{"KILL": syscall.SIGKILL, "TERM": syscall.SIGTERM}

func (c *Control) instances(w http.ResponseWriter, _ *http.Request) {
	cl := c.cluster.Load()
	if cl == nil {
		http.Error(w, "not a multi-instance run", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"names": cl.Names(), "hits": cl.Proxy.Hits(), "ready": cl.Proxy.Ready()})
}

func (c *Control) signal(w http.ResponseWriter, r *http.Request) {
	var body struct{ Instance, Signal string }
	cl := c.cluster.Load()
	if cl == nil {
		http.Error(w, "not a multi-instance run", http.StatusNotFound)
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "want {instance, signal}", http.StatusBadRequest)
		return
	}
	sig, ok := signals[body.Signal]
	if !ok {
		http.Error(w, "signal must be KILL or TERM", http.StatusBadRequest)
		return
	}
	if err := cl.Signal(body.Instance, sig); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) restart(w http.ResponseWriter, r *http.Request) {
	var body struct{ Instance string }
	cl := c.cluster.Load()
	if cl == nil {
		http.Error(w, "not a multi-instance run", http.StatusNotFound)
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "want {instance}", http.StatusBadRequest)
		return
	}
	if err := cl.Restart(r.Context(), body.Instance); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
