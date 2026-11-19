package migrate

import (
	"context"
	"fmt"
	"net/http"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/scenario"
)

// pngBase64 is a 1x1 PNG.
const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// written are the ids the writer phase saw, which the reads name.
type written struct {
	// sessions by name, and the tree of each.
	sessions map[string]string
	trees    map[string]string
	// users of each session, by name.
	owner map[string]string
}

func (w *written) add(name, user, thread, session string) {
	w.sessions[name], w.trees[name], w.owner[name] = session, thread, user
}

// writeOIDC is the first database's history, written through the old
// server by alice (a sub that is a well-formed id) and bob (one that is
// not): alice's own provider, catalog model, binding and agent; a second
// provider with a model of its own, which historicSQL puts on a computer;
// chats on the deployment channel and on her provider; a branch below a
// reply, a root edit, a regenerate, an inline image, a reply cut by the
// length limit, preferences; bob's chat.
func writeOIDC(ctx context.Context, c *client, up *fakeup.Server) (*written, error) {
	w := &written{sessions: map[string]string{}, trees: map[string]string{}, owner: map[string]string{}}
	steps := []func() error{
		func() error {
			_, err := c.must(ctx, "provider", alice, http.MethodPost, "/v1/providers", map[string]any{
				"id": "mine", "name": "Mine", "base_url": up.URL(), "api_key": "sk-alice-own", "execution_mode": "server",
				"supported_formats": []string{"openai"}}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "model", alice, http.MethodPost, "/v1/models", map[string]any{
				"id": "alice-model", "name": "Alice Model", "context_window": 64000, "thinking_levels": []string{"low", "high"}},
				http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "binding", alice, http.MethodPost, "/v1/providers/mine/bindings", map[string]any{
				"model_id": "alice-model", "override_api_id": "up-model", "supported_formats": []string{"openai"}}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "lan provider", alice, http.MethodPost, "/v1/providers", map[string]any{
				"id": "lan", "name": "LAN", "base_url": "http://192.168.1.20:11434/v1", "api_key": "sk-alice-lan",
				"execution_mode": "server", "supported_formats": []string{"openai"}}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "lan model", alice, http.MethodPost, "/v1/models", map[string]any{
				"id": "lan-model", "name": "LAN Model", "context_window": 32000}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "lan binding", alice, http.MethodPost, "/v1/providers/lan/bindings", map[string]any{
				"model_id": "lan-model", "supported_formats": []string{"openai"}}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "agent", alice, http.MethodPost, "/v1/agents", map[string]any{
				"name": "Helper", "system_prompt": "You help.", "model": "alice-model", "thinking": "high", "tools": []string{}},
				http.StatusCreated)
			return err
		},
		func() error {
			t, s, err := c.chat(ctx, "plain", alice, chatBody("run-plain", "Hello there "+fakeup.Marker("plain")))
			w.add("plain", alice, t, s)
			return err
		},
		func() error {
			body := chatBody("run-plain-2", "And a second question "+fakeup.Marker("plain"))
			body["sessionId"] = w.sessions["plain"]
			_, _, err := c.chat(ctx, "plain 2", alice, body)
			return err
		},
		func() error {
			h, err := c.must(ctx, "plain history", alice, http.MethodGet, "/v1/sessions/"+w.sessions["plain"], nil)
			if err != nil {
				return err
			}
			body := chatBody("run-branch", "A different follow-up "+fakeup.Marker("branch"))
			body["threadId"], body["branchParentMessageId"] = w.trees["plain"], messageID(h, 1)
			t, s, err := c.chat(ctx, "branch", alice, body)
			w.add("branch", alice, t, s)
			return err
		},
		func() error {
			body := chatBody("run-root", "Start over "+fakeup.Marker("root"))
			body["threadId"], body["sessionId"], body["branchFromRoot"] = w.trees["plain"], w.sessions["plain"], true
			t, s, err := c.chat(ctx, "root edit", alice, body)
			w.add("root", alice, t, s)
			return err
		},
		func() error {
			body := chatBody("run-regen", "And a second question "+fakeup.Marker("plain"))
			body["threadId"], body["sessionId"], body["regenerate"] = w.trees["plain"], w.sessions["plain"], true
			t, s, err := c.chat(ctx, "regenerate", alice, body)
			w.add("regen", alice, t, s)
			return err
		},
		func() error {
			body := map[string]any{"runId": "run-own", "messages": []any{userText("On my own channel " + fakeup.Marker("own"))},
				"forwardedProps": map[string]any{"model": "alice-model", "mode": "chat"}}
			t, s, err := c.chat(ctx, "own channel", alice, body)
			w.add("own", alice, t, s)
			return err
		},
		func() error {
			body := map[string]any{"runId": "run-image", "messages": []any{map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "What is this " + fakeup.Marker("image")},
				map[string]any{"type": "binary", "mimeType": "image/png", "data": pngBase64}}}},
				"forwardedProps": map[string]any{"model": scenario.Model, "mode": "chat"}}
			t, s, err := c.chat(ctx, "image", alice, body)
			w.add("image", alice, t, s)
			return err
		},
		func() error {
			t, s, err := c.chat(ctx, "long", alice, chatBody("run-long-cut", "Write a long essay "+fakeup.Marker("long")))
			w.add("long", alice, t, s)
			return err
		},
		func() error {
			_, err := c.must(ctx, "preferences", alice, http.MethodPut, "/v1/preferences", map[string]any{
				"memory_enabled": true, "manual_channel_switch": true})
			return err
		},
		func() error {
			t, s, err := c.chat(ctx, "bob", bob, chatBody("run-bob", "Hi from bob "+fakeup.Marker("bob")))
			w.add("bob", bob, t, s)
			return err
		},
	}
	for i, step := range steps {
		if err := step(); err != nil {
			return w, fmt.Errorf("writer step %d: %w", i, err)
		}
	}
	return w, nil
}

// oidcReplies are the writer phase's model answers.
func oidcReplies(up *fakeup.Server) {
	up.Push("plain", fakeup.Reply{Text: "first answer", Reasoning: "thinking it over"}, fakeup.Reply{Text: "second answer"},
		fakeup.Reply{Text: "regenerated answer"})
	up.Push("branch", fakeup.Reply{Text: "branch answer"})
	up.Push("root", fakeup.Reply{Text: "root answer"})
	up.Push("own", fakeup.Reply{Text: "own channel answer"})
	up.Push("image", fakeup.Reply{Text: "a single pixel"})
	up.Push("long", fakeup.Reply{Text: "partial", FinishReason: "length"})
	up.Push("bob", fakeup.Reply{Text: "hi bob"})
}

// historicSQL turns rows the old server wrote into the shapes its later
// backfills handled: a run on an unsaved agent, an assistant row from
// before modes, a thinking column from before levels, a hidden injection,
// a call left without a result (one with the stream index it was stored
// under, one without any), a memory context stored as JSON null,
// stage-1 memory output, a usage row whose completion left out the
// reasoning its total counts (Grok's report, D-utk-2). It also makes what
// production has and the old server here cannot write: a reply of the
// ownerless agent the old server seeds (made with auth off), and alice's
// second provider on a paired computer (machines are off here).
func historicSQL(w *written) []string {
	plain := w.sessions["plain"]
	return []string{
		`INSERT INTO agents (id, name, created_by, description, system_prompt, tools) VALUES
			('agent_common', 'common', '', 'Built-in debug agent', '', '["agent"]') ON CONFLICT (id) DO NOTHING`,
		`UPDATE messages SET agent_id = 'agent_common', mode = 'agent' WHERE id = (SELECT max(id) FROM messages WHERE session_id = '` +
			w.sessions["image"] + `' AND role = 'assistant')`,
		`UPDATE providers SET execution_mode = 'machine', machine_id = 'm-af3d6cdf' WHERE id = 'lan' AND user_id = '` + alice + `'`,
		`UPDATE messages SET agent_id = 'temporary', mode = 'chat' WHERE id = (SELECT min(id) FROM messages WHERE session_id = '` +
			plain + `' AND role = 'assistant')`,
		`UPDATE messages SET mode = NULL WHERE id = (SELECT max(id) FROM messages WHERE session_id = '` + plain + `' AND role = 'assistant')`,
		`ALTER TABLE agents ALTER COLUMN thinking TYPE boolean USING CASE thinking WHEN 'high' THEN true WHEN 'off' THEN false END`,
		appendMessages(plain,
			`{"role":"user","content":"根据用户云空间记忆文件 .agents/memory/memory.md 自动注入\nlikes tea","extra":{"hidden":true}}`,
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_dangling","type":"function","function":{"name":"Read","arguments":"{}"}}],"extra":{"_message_uid":"msg_assistant_0"}}`,
			`{"role":"user","content":"never mind","extra":{"_message_uid":"msg_client_1"}}`,
			`{"role":"assistant","content":"","tool_calls":[{"index":3,"id":"call_indexed","type":"function","function":{"name":"Read","arguments":"{}"}}],"extra":{"_message_uid":"msg_assistant_2"}}`,
			`{"role":"user","content":"go on","extra":{"_message_uid":"msg_client_2"}}`,
			`{"role":"assistant","content":"ok","extra":{"_message_uid":"msg_assistant_1","_reasoning_ms":1200}}`),
		// The rows written at the tail are the last run's, as a run writes them.
		`UPDATE conversation_runs SET final_message_id = (SELECT max(id) FROM messages WHERE session_id = '` + plain + `')
			WHERE run_id = (SELECT run_id FROM conversation_runs WHERE session_id = '` + plain + `' ORDER BY started_at DESC LIMIT 1)`,
		`UPDATE sessions SET memory_context = 'null'::jsonb WHERE id = '` + w.sessions["branch"] + `'`,
		`UPDATE sessions SET memory_context = '["likes tea"]'::jsonb WHERE id = '` + plain + `'`,
		`INSERT INTO memory_stage1_outputs (user_id, thread_id, source_updated_at, raw_memory, rollout_summary, rollout_slug, generated_at)
			SELECT '` + alice + `', memory_source_id, 100, '', 'alice likes tea', 'tea', 200 FROM sessions WHERE id = '` + plain + `'`,
		`INSERT INTO memory_stage1_progress (user_id, thread_id, watermark) SELECT '` + alice + `', memory_source_id, 100 FROM sessions WHERE id = '` + plain + `'`,
		`INSERT INTO memory_consolidation_progress (user_id, max_thread_count, phase2_not_before) VALUES ('` + alice + `', 1, 0)`,
		`INSERT INTO usage_events (user_id, user_name, model, source, provider_id, prompt_tokens, completion_tokens, total_tokens, success)
			SELECT user_id, user_name, 'grok-4.5', 'config', '', 663, 50, 837, true FROM usage_events WHERE user_id = '` + alice + `' LIMIT 1`,
	}
}

// appendMessages adds message_data rows after the session's tail, one
// after another, with the role each names.
func appendMessages(session string, datas ...string) string {
	sql := "DO $$ DECLARE tail bigint; BEGIN\n"
	sql += "SELECT max(id) INTO tail FROM messages WHERE session_id = '" + session + "';\n"
	for _, d := range datas {
		sql += "INSERT INTO messages (session_id, parent_id, role, message_data, created_at) VALUES ('" + session +
			"', tail, ('" + d + "'::jsonb)->>'role', '" + d + "'::jsonb, now()) RETURNING id INTO tail;\n"
	}
	return sql + "END $$"
}
