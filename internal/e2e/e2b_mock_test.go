//go:build e2e

package e2e

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// e2bMock is a lightweight in-process mock of the E2B Control Plane and envd
// endpoints sufficient to verify cmd/server --sandbox=e2b end to end.
type e2bMock struct {
	ctrlSrv *httptest.Server
	envdSrv *httptest.Server
	apiKey  string

	mu        sync.Mutex
	seq       int
	sandboxes map[string]*e2bMockSandbox
	idem      map[string]string
}

type e2bMockSandbox struct {
	id         string
	templateID string
	token      string
	state      string // "running" | "paused"
	startedAt  string
	endAt      string
	metadata   map[string]string
}

func newE2BMock(t *testing.T) *e2bMock {
	t.Helper()
	m := &e2bMock{
		apiKey:    "e2b_e2e_test_key",
		sandboxes: map[string]*e2bMockSandbox{},
		idem:      map[string]string{},
	}
	m.ctrlSrv = httptest.NewServer(http.HandlerFunc(m.handleControl))
	m.envdSrv = httptest.NewServer(http.HandlerFunc(m.handleEnvd))
	t.Cleanup(func() {
		m.envdSrv.Close()
		m.ctrlSrv.Close()
	})
	return m
}

// deployConfigFile writes an E2B deploy-config YAML with any extra top-level
// YAML appended (such as a machines section).
func (m *e2bMock) deployConfigFile(t *testing.T, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "e2b-deploy.yaml")
	cfg := fmt.Sprintf(`e2b:
  enabled: true
  api_key: %q
  api_url: %q
  sandbox_url: %q
  template: "mochy-base"
  heavy_template: "mochy-heavy"
`, m.apiKey, m.ctrlSrv.URL, m.envdSrv.URL) + extra
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (m *e2bMock) stateOf(sandboxID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sb, ok := m.sandboxes[sandboxID]
	if !ok {
		return "", false
	}
	return sb.state, true
}

func (m *e2bMock) handleControl(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-API-KEY") != m.apiKey {
		writeMockJSON(w, http.StatusUnauthorized, map[string]any{"code": 401, "message": "invalid api key"})
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/v2/sandboxes":
		m.handleCreate(w, r)
	case r.Method == http.MethodGet && path == "/v2/sandboxes":
		m.handleList(w, r)
	case strings.HasPrefix(path, "/sandboxes/") || strings.HasPrefix(path, "/v2/sandboxes/"):
		rest := strings.TrimPrefix(path, "/v2/sandboxes/")
		rest = strings.TrimPrefix(rest, "/sandboxes/")
		sid, action, _ := strings.Cut(rest, "/")
		switch {
		case r.Method == http.MethodGet && action == "":
			m.handleGet(w, sid)
		case r.Method == http.MethodPost && action == "pause":
			m.handlePause(w, sid)
		case r.Method == http.MethodPost && action == "connect":
			m.handleConnect(w, r, sid)
		case r.Method == http.MethodPost && action == "timeout":
			m.handleTimeout(w, r, sid)
		case r.Method == http.MethodDelete && action == "":
			m.handleDelete(w, sid)
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

func (m *e2bMock) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TemplateID string            `json:"templateID"`
		Timeout    int               `json:"timeout"`
		Metadata   map[string]string `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeMockJSON(w, http.StatusBadRequest, map[string]any{"code": 400, "message": err.Error()})
		return
	}
	idem := r.Header.Get("Idempotency-Key")
	m.mu.Lock()
	if idem != "" {
		if sid, ok := m.idem[idem]; ok {
			if sb := m.sandboxes[sid]; sb != nil {
				resp := sb.createResp()
				m.mu.Unlock()
				writeMockJSON(w, http.StatusCreated, resp)
				return
			}
		}
	}
	m.seq++
	sid := fmt.Sprintf("e2bsbx%04d", m.seq)
	now := time.Now().UTC()
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 300
	}
	meta := map[string]string{}
	for k, v := range req.Metadata {
		meta[k] = v
	}
	sb := &e2bMockSandbox{
		id:         sid,
		templateID: req.TemplateID,
		token:      "tok-" + sid,
		state:      "running",
		startedAt:  now.Format(time.RFC3339Nano),
		endAt:      now.Add(time.Duration(timeout) * time.Second).Format(time.RFC3339Nano),
		metadata:   meta,
	}
	m.sandboxes[sid] = sb
	if idem != "" {
		m.idem[idem] = sid
	}
	resp := sb.createResp()
	m.mu.Unlock()
	writeMockJSON(w, http.StatusCreated, resp)
}

func (m *e2bMock) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	wantStates := map[string]bool{}
	if st := q.Get("state"); st != "" {
		for s := range strings.SplitSeq(st, ",") {
			wantStates[strings.TrimSpace(s)] = true
		}
	}
	wantMeta := map[string]string{}
	if rawMeta := q.Get("metadata"); rawMeta != "" {
		if parsed, err := url.ParseQuery(rawMeta); err == nil {
			for k, vs := range parsed {
				if len(vs) > 0 {
					wantMeta[k] = vs[0]
				}
			}
		}
	}
	m.mu.Lock()
	ids := make([]string, 0, len(m.sandboxes))
	for id := range m.sandboxes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		sb := m.sandboxes[id]
		if len(wantStates) > 0 && !wantStates[sb.state] {
			continue
		}
		match := true
		for k, v := range wantMeta {
			if sb.metadata[k] != v {
				match = false
				break
			}
		}
		if match {
			out = append(out, sb.listObj())
		}
	}
	m.mu.Unlock()
	writeMockJSON(w, http.StatusOK, out)
}

func (m *e2bMock) handleGet(w http.ResponseWriter, sid string) {
	m.mu.Lock()
	sb := m.sandboxes[sid]
	m.mu.Unlock()
	if sb == nil {
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "not found"})
		return
	}
	writeMockJSON(w, http.StatusOK, sb.detailObj())
}

func (m *e2bMock) handlePause(w http.ResponseWriter, sid string) {
	m.mu.Lock()
	sb := m.sandboxes[sid]
	if sb == nil {
		m.mu.Unlock()
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "not found"})
		return
	}
	if sb.state == "paused" {
		m.mu.Unlock()
		writeMockJSON(w, http.StatusConflict, map[string]any{"code": 409, "message": "already paused"})
		return
	}
	sb.state = "paused"
	m.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (m *e2bMock) handleConnect(w http.ResponseWriter, r *http.Request, sid string) {
	var req struct {
		Timeout int `json:"timeout"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	m.mu.Lock()
	sb := m.sandboxes[sid]
	if sb == nil {
		m.mu.Unlock()
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "not found"})
		return
	}
	wasPaused := sb.state == "paused"
	sb.state = "running"
	if req.Timeout > 0 {
		sb.endAt = time.Now().UTC().Add(time.Duration(req.Timeout) * time.Second).Format(time.RFC3339Nano)
	}
	resp := sb.createResp()
	m.mu.Unlock()
	if wasPaused {
		writeMockJSON(w, http.StatusCreated, resp)
		return
	}
	writeMockJSON(w, http.StatusOK, resp)
}

func (m *e2bMock) handleTimeout(w http.ResponseWriter, r *http.Request, sid string) {
	var req struct {
		Timeout int `json:"timeout"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	m.mu.Lock()
	sb := m.sandboxes[sid]
	if sb == nil {
		m.mu.Unlock()
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "not found"})
		return
	}
	if req.Timeout > 0 {
		sb.endAt = time.Now().UTC().Add(time.Duration(req.Timeout) * time.Second).Format(time.RFC3339Nano)
	}
	m.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (m *e2bMock) handleDelete(w http.ResponseWriter, sid string) {
	m.mu.Lock()
	sb := m.sandboxes[sid]
	delete(m.sandboxes, sid)
	for k, v := range m.idem {
		if v == sid {
			delete(m.idem, k)
		}
	}
	m.mu.Unlock()
	if sb == nil {
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "not found"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *e2bMock) handleEnvd(w http.ResponseWriter, r *http.Request) {
	sid := r.Header.Get("E2b-Sandbox-Id")
	m.mu.Lock()
	sb := m.sandboxes[sid]
	m.mu.Unlock()
	if sb == nil || sb.state != "running" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if r.Header.Get("X-Access-Token") != sb.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/health":
		w.WriteHeader(http.StatusNoContent)
	case "/files":
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeMockJSON(w, http.StatusOK, []map[string]any{{"path": r.URL.Query().Get("path")}})
	case "/filesystem.Filesystem/Stat":
		writeMockJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "not found"})
	case "/process.Process/Start":
		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)
		writeConnectFrame(w, 0x00, `{"event":{"start":{"pid":101}}}`)
		writeConnectFrame(w, 0x00, `{"event":{"end":{"exitCode":0,"exited":true}}}`)
		writeConnectFrame(w, 0x02, `{}`)
	default:
		http.NotFound(w, r)
	}
}

func (sb *e2bMockSandbox) createResp() map[string]any {
	return map[string]any{
		"sandboxID":       sb.id,
		"templateID":      sb.templateID,
		"alias":           sb.templateID,
		"envdVersion":     "0.5.7",
		"envdAccessToken": sb.token,
		"domain":          "e2b.local",
	}
}

func (sb *e2bMockSandbox) listObj() map[string]any {
	return map[string]any{
		"sandboxID":   sb.id,
		"templateID":  sb.templateID,
		"alias":       sb.templateID,
		"startedAt":   sb.startedAt,
		"endAt":       sb.endAt,
		"metadata":    sb.metadata,
		"state":       sb.state,
		"envdVersion": "0.5.7",
	}
}

func (sb *e2bMockSandbox) detailObj() map[string]any {
	obj := sb.listObj()
	obj["envdAccessToken"] = sb.token
	obj["domain"] = "e2b.local"
	return obj
}

func writeConnectFrame(w http.ResponseWriter, flags byte, payload string) {
	var hdr [5]byte
	hdr[0] = flags
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	_, _ = w.Write(hdr[:])
	_, _ = w.Write([]byte(payload))
}

func writeMockJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
