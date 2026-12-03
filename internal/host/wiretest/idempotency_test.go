package wiretest

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestCompatRunIDIdempotency(t *testing.T) {
	t.Parallel()
	db, err := pg.Open(t.Context(), matrix.PGDatabase(t), wire.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	gate := fakeoai.NewGate()
	up := fakeoai.New(t, fakeoai.Reply{Content: []string{"one reply"}, Hold: gate, HoldBefore: 1})
	c := newClient(t, db, up)
	body := c.chat("same-key", "one input")
	const n = 10
	replies := make([]string, n)
	statuses := make([]int, n)
	var wg sync.WaitGroup
	ready := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-ready
			r := c.request(http.MethodPost, "/api/v1/chat", body, token)
			replies[i], statuses[i] = r.Body.String(), r.Code
		})
	}
	close(ready)
	select {
	case <-gate.Reached():
	case <-t.Context().Done():
		t.Fatal("model never reached")
	}
	gate.Release()
	wg.Wait()
	var branch string
	for i, reply := range replies {
		fs := frames(t, reply)
		if statuses[i] != 200 || len(fs) == 0 || fs[0]["type"] != "RUN_STARTED" || fs[0]["runId"] != "same-key" || fs[len(fs)-1]["type"] != "RUN_FINISHED" {
			t.Fatalf("request %d: %d %s", i, statuses[i], reply)
		}
		if i == 0 {
			branch, _ = fs[0]["sessionId"].(string)
		}
		if fs[0]["sessionId"] != branch {
			t.Fatalf("request %d branch %v, want %s", i, fs[0]["sessionId"], branch)
		}
	}
	assertSingle := func() {
		t.Helper()
		var runs int
		if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
			return query.Of(s).QueryRow(`SELECT count(*) FROM execution_runs`).Scan(&runs)
		}); err != nil {
			t.Fatal(err)
		}
		if runs != 1 || len(up.Requests()) != 1 {
			t.Fatalf("runs %d, model calls %d", runs, len(up.Requests()))
		}
	}
	assertSingle()
	r := c.request(http.MethodPost, "/api/v1/chat", body, token)
	fs := frames(t, r.Body.String())
	if r.Code != 200 || len(fs) == 0 || fs[0]["type"] != "RUN_STARTED" || fs[len(fs)-1]["type"] != "RUN_FINISHED" {
		t.Fatalf("replay: %d %s", r.Code, r.Body.String())
	}
	assertSingle()
	// Retired executor fields do not participate in the admission hash.
	var retry map[string]any
	if err := json.Unmarshal([]byte(body), &retry); err != nil {
		t.Fatal(err)
	}
	retry["clientExecutorId"] = "retired-client"
	raw, err := json.Marshal(retry)
	if err != nil {
		t.Fatal(err)
	}
	r = c.request(http.MethodPost, "/api/v1/chat", string(raw), token)
	if r.Code != 200 {
		t.Fatalf("retired field replay: %d %s", r.Code, r.Body.String())
	}
	assertSingle()

	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"message", func(b map[string]any) {
			b["messages"].([]any)[0].(map[string]any)["content"] = []any{map[string]any{"type": "text", "text": "different"}}
		}},
		{"message id", func(b map[string]any) { b["messages"].([]any)[0].(map[string]any)["id"] = "different-message" }},
		{"model", func(b map[string]any) { b["forwardedProps"].(map[string]any)["model"] = "different-model" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b map[string]any
			if err := json.Unmarshal([]byte(body), &b); err != nil {
				t.Fatal(err)
			}
			tc.change(b)
			raw, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			r := c.request(http.MethodPost, "/api/v1/chat", string(raw), token)
			var problem struct {
				Code string `json:"code"`
			}
			// A replayed stream is not JSON: check the status first so a missing
			// conflict reads as a status, not as a decode error.
			if r.Code != 409 {
				t.Fatalf("changed body: %d %.200s", r.Code, r.Body.String())
			}
			if err := json.Unmarshal(r.Body.Bytes(), &problem); err != nil || problem.Code != "RUN_CONFLICT" {
				t.Fatalf("changed body: %d %s (%v)", r.Code, r.Body.String(), err)
			}
			assertSingle()
		})
	}
}

func TestCompatRunKeysAreScopedToOwner(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("first owner"), fakeoai.Text("second owner"), fakeoai.Text("third reply"), fakeoai.Text("fourth reply"))
		first := newClient(t, db, up)
		second := clientAs(t, first.h, up, otherToken)
		a := first.request(http.MethodPost, "/api/v1/chat", first.chat("shared-key", "first question"), token)
		b := second.request(http.MethodPost, "/api/v1/chat", second.chat("shared-key", "second question"), otherToken)
		fa, fb := frames(t, a.Body.String()), frames(t, b.Body.String())
		if a.Code != 200 || b.Code != 200 || len(fa) == 0 || len(fb) == 0 ||
			fa[0]["type"] != "RUN_STARTED" || fa[len(fa)-1]["type"] != "RUN_FINISHED" ||
			fb[0]["type"] != "RUN_STARTED" || fb[len(fb)-1]["type"] != "RUN_FINISHED" {
			t.Fatalf("chat statuses %d %s / %d %s", a.Code, a.Body.String(), b.Code, b.Body.String())
		}
		if fa[0]["sessionId"] == fb[0]["sessionId"] || len(up.Requests()) != 2 {
			t.Fatal("owners shared an admission")
		}
		for _, tc := range []struct {
			path, body, key string
			status          int
		}{
			{"/api/runs/stop", `{"key":"first-next-native"}`, "first-next-native", 204},
			{"/api/v1/runs/first-next-compat/cancel", `{}`, "first-next-compat", 200},
		} {
			if r := second.request(http.MethodPost, tc.path, tc.body, otherToken); r.Code != tc.status {
				t.Fatalf("owner stop %s: %d %s", tc.path, r.Code, r.Body.String())
			}
			if r := first.request(http.MethodPost, "/api/v1/chat", first.chat(tc.key, "still allowed"), token); r.Code != 200 {
				t.Fatalf("other owner's stop crossed namespaces: %d %s", r.Code, r.Body.String())
			}
		}
	})
}
