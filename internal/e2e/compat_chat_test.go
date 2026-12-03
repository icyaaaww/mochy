//go:build e2e

package e2e

import (
	"bufio"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The old chat entry through compat.Handler: POST /api/v1/chat admits and
// streams the run in the same response, from RUN_STARTED to RUN_FINISHED.
func TestCompatChatStreams(t *testing.T) {
	t.Parallel()
	up := fakeoai.New(t, fakeoai.Text("hello"))
	s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
	preset := s.configure(up)
	body := map[string]any{"runId": "run-compat", "messages": []any{map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "hi"}}}},
		"forwardedProps": map[string]any{"agent": preset, "mode": "chat"}}
	resp, err := s.http.Do(s.request(http.MethodPost, "/api/v1/chat", body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/chat = %d", resp.StatusCode)
	}
	var seen []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Event struct {
				Type string `json:"type"`
			} `json:"event"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("frame %q: %v", line, err)
		}
		typ := ev.Event.Type
		if typ == "" {
			typ = ev.Type
		}
		seen = append(seen, typ)
		if typ == "RUN_FINISHED" || typ == "RUN_ERROR" {
			break
		}
	}
	if len(seen) == 0 || seen[0] != "RUN_STARTED" || seen[len(seen)-1] != "RUN_FINISHED" {
		t.Fatalf("stream %v, want RUN_STARTED ... RUN_FINISHED", seen)
	}
}
