package launch

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
)

// The known channel the egress answers as: DeepSeek (preset "deepseek",
// model list "openai", balance "deepseek"), reached at plain http on its own
// host so the server matches it by host and no TLS is involved.
const (
	EgressHost = "api.deepseek.com"
	// EgressKey is the key the fake accepts; any other is refused with 401.
	EgressKey = "sk-e2e-deepseek-good"
	// EgressBalance is the CNY balance it reports.
	EgressBalance = "79.37"
)

// EgressModels are the ids its model list names: no catalog model's, so
// none is checked for the user and no chat is routed through the channel.
var EgressModels = []string{"e2e-ds-flash", "e2e-ds-pro"}

// EgressRequest is one request a server sent out through the egress.
type EgressRequest struct {
	Method string `json:"method"`
	Host   string `json:"host"`
	Path   string `json:"path"`
	Keyed  bool   `json:"keyed"` // carried EgressKey
	Status int    `json:"status"`
}

// Egress is the HTTP proxy the servers are given as HTTP_PROXY and
// HTTPS_PROXY: it answers plain http requests to EgressHost as that
// channel would and refuses everything else (CONNECT included), so no
// request ever reaches a real provider. Loopback is never proxied
// (net/http), so the deploy channel on the fake upstream is unaffected.
type Egress struct {
	srv *http.Server
	ln  net.Listener

	mu   sync.Mutex
	reqs []EgressRequest
}

// StartEgress serves the proxy on a loopback port.
func StartEgress() (*Egress, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	e := &Egress{ln: ln}
	e.srv = &http.Server{Handler: http.HandlerFunc(e.serve)}
	go e.srv.Serve(ln)
	return e, nil
}

// URL is the proxy URL.
func (e *Egress) URL() string { return "http://" + e.ln.Addr().String() }

// Env is what a server process gets so its outbound requests go here.
func (e *Egress) Env() []string {
	return []string{"HTTP_PROXY=" + e.URL(), "HTTPS_PROXY=" + e.URL()}
}

// Requests returns a copy of every request seen, in arrival order.
func (e *Egress) Requests() []EgressRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]EgressRequest(nil), e.reqs...)
}

// Close stops the proxy.
func (e *Egress) Close() { _ = e.srv.Close() }

func (e *Egress) serve(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Hostname()
	if host == "" {
		host, _, _ = strings.Cut(r.Host, ":")
	}
	rec := EgressRequest{Method: r.Method, Host: host, Path: r.URL.Path,
		Keyed: r.Header.Get("Authorization") == "Bearer "+EgressKey}
	status := http.StatusBadGateway
	switch {
	case r.Method == http.MethodConnect || host != EgressHost || r.URL.Scheme != "http":
		http.Error(w, "e2e egress: refused", status)
	default:
		status = deepseek(w, r, rec.Keyed)
	}
	rec.Status = status
	e.mu.Lock()
	e.reqs = append(e.reqs, rec)
	e.mu.Unlock()
}

// deepseek answers GET /models and GET /user/balance in DeepSeek's shapes
// (the old backend's probe testdata ds_models.json, ds_balance.json,
// ds_bad.json) and returns the status sent.
func deepseek(w http.ResponseWriter, r *http.Request, keyed bool) int {
	if r.Method != http.MethodGet || (r.URL.Path != "/models" && r.URL.Path != "/user/balance") {
		return writeEgress(w, http.StatusNotFound, map[string]any{"error": map[string]any{"message": "not found"}})
	}
	if !keyed {
		return writeEgress(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{
			"message": "Authentication Fails, Your api key is invalid", "type": "authentication_error",
			"param": nil, "code": "invalid_request_error"}})
	}
	if r.URL.Path == "/user/balance" {
		return writeEgress(w, http.StatusOK, map[string]any{"is_available": true, "balance_infos": []any{map[string]any{
			"currency": "CNY", "total_balance": EgressBalance, "granted_balance": "0.00", "topped_up_balance": EgressBalance}}})
	}
	data := make([]any, 0, len(EgressModels))
	for _, id := range EgressModels {
		data = append(data, map[string]any{"id": id, "object": "model", "owned_by": "deepseek"})
	}
	return writeEgress(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func writeEgress(w http.ResponseWriter, status int, v any) int {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
	return status
}
