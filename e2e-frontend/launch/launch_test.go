package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/e2efrontend/proxy"
)

func post(t *testing.T, url, body string) int {
	t.Helper()
	r, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

// The control endpoint queues a lane's replies, and the throttle passes a
// stream through with a pause after every event.
func TestControlAndThrottle(t *testing.T) {
	up, err := fakeup.Start(Model)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	c, err := StartControl(up, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	th, err := StartThrottle(up.URL(), 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer th.Close()

	if got := post(t, c.URL()+"/push", `{"lane":"l1","replies":[{"text":"abcdef","chunks":3}]}`); got != http.StatusNoContent {
		t.Fatalf("push: %d", got)
	}
	if got := post(t, c.URL()+"/push", `{"replies":[]}`); got != http.StatusBadRequest {
		t.Errorf("push without lane: %d", got)
	}
	if got := post(t, c.URL()+"/release", `{"gate":"nope"}`); got != http.StatusNotFound {
		t.Errorf("release unknown gate: %d", got)
	}
	body := `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi [[lane:l1]]"}]}`
	start := time.Now()
	r, err := http.Post(th.URL()+"/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	// role, 3 chunks, finish, [DONE]: six events, five pauses at least.
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Errorf("stream took %s, want the pauses", took)
	}
	if n := bytes.Count(raw, []byte("data: ")); n != 6 {
		t.Errorf("%d events:\n%s", n, raw)
	}
	resp, err := http.Get(c.URL() + "/requests?lane=l1")
	if err != nil {
		t.Fatal(err)
	}
	var reqs []fakeup.Request
	if err := json.NewDecoder(resp.Body).Decode(&reqs); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(reqs) != 1 || reqs[0].Lane != "l1" {
		t.Errorf("requests %+v", reqs)
	}
}

func TestWriteDeployNamesTheChannelModel(t *testing.T) {
	path, err := writeDeploy(t.TempDir(), "http://up/v1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	raw := string(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"default_model": "difftest-model"`, `"base_url": "http://up/v1"`, `"name": "Difftest Model"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("deploy config lacks %s:\n%s", want, raw)
		}
	}
}

// GET /instances tells the driver which instances the proxy routes to, so a
// flow waits for a drain or a restart to show instead of for a clock.
func TestInstancesReportReadiness(t *testing.T) {
	ready := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer ready.Close()
	draining := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer draining.Close()
	p, err := proxy.Start("127.0.0.1:0", []string{"i1", "i2"}, []string{ready.URL, draining.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	up, err := fakeup.Start(Model)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	c, err := StartControl(up, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetCluster(&Cluster{Proxy: p, names: []string{"i1", "i2"}})
	resp, err := http.Get(c.URL() + "/instances")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct {
		Names []string
		Ready map[string]bool
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Names) != 2 || !got.Ready["i1"] || got.Ready["i2"] {
		t.Errorf("instances %+v, want i1 ready and i2 not", got)
	}
}
