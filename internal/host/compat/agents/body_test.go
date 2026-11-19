package agents

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Agent bodies are bounded at 16 MiB (decisions.md 3.4): a body of exactly
// that size is read, one byte more is a 400 and changes nothing. The old
// handlers read the body unbounded, so the bound sits well above anything a
// prompt can use: the largest model window is about a million tokens, a few
// MiB of text.
func TestAgentBodyCaps(t *testing.T) {
	const maxBody = 16 << 20
	seed := func(f *fakeAgents) {
		if code, body := call(t, server(f, plainModel), http.MethodPost, "/v1/agents", `{"name":"seed"}`); code != http.StatusCreated {
			t.Fatalf("seed = %d %s", code, body)
		}
	}
	for _, route := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"create", http.MethodPost, "/v1/agents", `{"name":"fresh"}`, http.StatusCreated},
		{"update", http.MethodPut, "/v1/agents/%s", `{"name":"renamed"}`, http.StatusOK},
		{"reorder", http.MethodPost, "/v1/agents/reorder", `{"ids":["%s"]}`, http.StatusNoContent},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, n := range []int{maxBody, maxBody + 1} {
				f := newFakeAgents()
				seed(f)
				id := string(f.order[0])
				path, body := route.path, route.body
				path = strings.Replace(path, "%s", id, 1)
				body = strings.Replace(body, "%s", id, 1)
				code, got := call(t, server(f, plainModel), route.method, path, strings.Repeat(" ", n-len(body))+body)
				want := route.status
				if n > maxBody {
					want = http.StatusBadRequest
				}
				if code != want {
					t.Fatalf("%d bytes: %d %.200s, want %d", n, code, got, want)
				}
				if n > maxBody && (len(f.order) != 1 || f.presets[f.order[0]].Spec.Name != "seed") {
					t.Fatalf("refused body changed the agents: %v", f.presets)
				}
			}
		})
	}
}

// A prompt past the old 1 MiB bound is saved and read back whole, on create
// and on update: the old handlers took any size.
func TestAgentPromptBeyondOneMiBIsSaved(t *testing.T) {
	prompt := func(c byte, n int) string { return strings.Repeat(string(c), n) }
	body := func(name, p string) string {
		raw, err := json.Marshal(map[string]string{"name": name, "system_prompt": p})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	read := func(raw string) (id, system string) {
		var a struct {
			ID           string `json:"id"`
			SystemPrompt string `json:"system_prompt"`
		}
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return a.ID, a.SystemPrompt
	}
	h := server(newFakeAgents(), plainModel)

	first := prompt('a', 4<<20)
	code, raw := call(t, h, http.MethodPost, "/v1/agents", body("big", first))
	if code != http.StatusCreated {
		t.Fatalf("create = %d %.200s", code, raw)
	}
	id, _ := read(raw)

	second := prompt('b', 5<<20)
	if code, raw = call(t, h, http.MethodPut, "/v1/agents/"+id, body("big", second)); code != http.StatusOK {
		t.Fatalf("update = %d %.200s", code, raw)
	}
	code, raw = call(t, h, http.MethodGet, "/v1/agents/"+id, "")
	if _, got := read(raw); code != http.StatusOK || got != second {
		t.Fatalf("read back = %d, %d bytes of prompt, want %d", code, len(got), len(second))
	}
}
