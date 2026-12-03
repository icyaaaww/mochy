package wire

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Imported results without names must still answer their original calls in
// the next native model request, after the history is stored and reloaded.
func TestImportResultNamesReachNextRequest(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		names := []string{"Agent", "Agent", "Glob", "Read", "Read", "Read"}
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Contents []struct {
					Parts []struct {
						Call   *struct{ Name string } `json:"functionCall"`
						Result *struct{ Name string } `json:"functionResponse"`
					}
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var calls, results []string
			for _, c := range body.Contents {
				for _, p := range c.Parts {
					if p.Call != nil {
						calls = append(calls, p.Call.Name)
					}
					if p.Result != nil {
						results = append(results, p.Result.Name)
					}
				}
			}
			if !slices.Equal(calls, names) || !slices.Equal(results, calls) {
				t.Errorf("native calls %v, results %v", calls, results)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if _, err := io.WriteString(w, geminiThinkingStream); err != nil {
				t.Error(err)
			}
		}))
		defer up.Close()
		old := oldDB{tree: legacyapp.Tree{ID: "tree_old", CreatedAt: oldT0,
			Sessions: []legacyapp.Session{{ID: "session_main", CreatedAt: oldT0}}}}
		old.messages = append(old.messages, oldMsg(1, "session_main", 0, "user", `{"role":"user","content":"work"}`))
		var calls []map[string]any
		for i, name := range names {
			calls = append(calls, map[string]any{"id": fmt.Sprintf("call-%d", i), "type": "function", "function": map[string]any{"name": name, "arguments": "{}"}})
		}
		data, err := json.Marshal(map[string]any{"role": "assistant", "tool_calls": calls})
		if err != nil {
			t.Fatal(err)
		}
		old.messages = append(old.messages, oldMsg(2, "session_main", 1, "assistant", string(data)))
		for i, name := range names {
			if name == "Agent" {
				name = ""
			}
			data, err := json.Marshal(map[string]any{"role": "tool", "tool_call_id": fmt.Sprintf("call-%d", i), "tool_name": name, "content": "done"})
			if err != nil {
				t.Fatal(err)
			}
			old.messages = append(old.messages, oldMsg(int64(i+3), "session_main", int64(i+2), "tool", string(data)))
		}
		const model = "gemini-4-carbon"
		dep := &DeployConfig{DefaultModel: model, Channels: []DeployChannel{{ID: "up", Name: "up", Format: "google", BaseURL: up.URL,
			Key: kernel.NewSecret("test-key"), Models: []DeployBinding{{ID: model}}}}}
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		opt := Options{Deploy: dep}
		if rep, err := importOld(t, db, plan, opt, old); err != nil || !rep.Clean() {
			t.Fatalf("import %+v: %v", rep, err)
		}
		p := newCompatProcPlan(t, db, opt, plan)
		p.start()
		request := p.chat("run-continued", "session_main", "continue")
		request["threadId"] = "tree_old"
		p.send(request)
	})
}
