package launch

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mochyai/difftest/fakeup"
)

// through sends a GET to target via the egress as a proxy, with key as the
// bearer when not empty.
func through(t *testing.T, e *Egress, target, key string) (int, string) {
	t.Helper()
	proxy, _ := url.Parse(e.URL())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// The egress answers as DeepSeek on its host: the model list and balance
// for the good key, 401 for any other; nothing else gets through.
func TestEgressAnswersAsDeepSeek(t *testing.T) {
	e, err := StartEgress()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	base := "http://" + EgressHost
	tests := []struct {
		name, target, key string
		status            int
		body              string
	}{
		{"model list", base + "/models", EgressKey, 200, `"id":"` + EgressModels[0] + `"`},
		{"balance", base + "/user/balance", EgressKey, 200, `"total_balance":"` + EgressBalance + `"`},
		{"refused key on the list", base + "/models", "sk-wrong", 401, "authentication_error"},
		{"refused key on the balance", base + "/user/balance", "sk-wrong", 401, "authentication_error"},
		{"no key", base + "/models", "", 401, "authentication_error"},
		{"unknown path", base + "/chat/completions", EgressKey, 404, ""},
		{"another host", "http://api.openai.com/v1/models", EgressKey, 502, "refused"},
		{"https is a CONNECT, refused", "https://" + EgressHost + "/models", EgressKey, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, body := through(t, e, tc.target, tc.key)
			if status != tc.status || !strings.Contains(body, tc.body) {
				t.Errorf("GET %s: %d %s, want %d with %q", tc.target, status, body, tc.status, tc.body)
			}
		})
	}
	reqs := e.Requests()
	if len(reqs) != len(tests) {
		t.Fatalf("recorded %d requests, want %d: %+v", len(reqs), len(tests), reqs)
	}
	if r := reqs[0]; r.Host != EgressHost || r.Path != "/models" || !r.Keyed || r.Status != 200 {
		t.Errorf("first record %+v", r)
	}
	if r := reqs[len(reqs)-1]; r.Method != http.MethodConnect || r.Status != http.StatusBadGateway {
		t.Errorf("CONNECT record %+v", r)
	}
}

// The server env names the egress for both schemes.
func TestEgressEnv(t *testing.T) {
	e, err := StartEgress()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	env := strings.Join(e.Env(), " ")
	if !strings.Contains(env, "HTTP_PROXY="+e.URL()) || !strings.Contains(env, "HTTPS_PROXY="+e.URL()) {
		t.Errorf("env %q", env)
	}
}

// GET /egress lists what the egress saw; without one it is 404. A pushed
// reply's reasoning reaches the stream as reasoning_content.
func TestControlEgressAndReasoning(t *testing.T) {
	up, err := fakeup.Start(Model)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	bare, err := StartControl(up, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer bare.Close()
	if r, err := http.Get(bare.URL() + "/egress"); err != nil || r.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /egress without one: %v %v", r, err)
	}
	e, err := StartEgress()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	c, err := StartControl(up, e)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	through(t, e, "http://"+EgressHost+"/models", EgressKey)
	resp, err := http.Get(c.URL() + "/egress")
	if err != nil {
		t.Fatal(err)
	}
	var got []EgressRequest
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(got) != 1 || got[0].Path != "/models" {
		t.Errorf("GET /egress: %+v", got)
	}

	if s := post(t, c.URL()+"/push", `{"lane":"r1","replies":[{"reasoning":"weigh it","text":"answer"}]}`); s != http.StatusNoContent {
		t.Fatalf("push: %d", s)
	}
	body := `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi [[lane:r1]]"}]}`
	r, err := http.Post(up.URL()+"/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(raw), `"reasoning_content":"weigh it"`) {
		t.Errorf("stream has no reasoning:\n%s", raw)
	}
}
