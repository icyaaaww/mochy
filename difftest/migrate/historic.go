package migrate

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/scenario"
)

// local is the auth-off user: the old empty user id.
const local = ""

// writeLocal is the second database's history, written by the auth-off
// user through an old server with a file store: an image stored by key,
// the user's own provider and agent, a branch, a pinned conversation.
func writeLocal(ctx context.Context, c *client, up *fakeup.Server) (*written, error) {
	w := &written{sessions: map[string]string{}, trees: map[string]string{}, owner: map[string]string{}}
	steps := []func() error{
		func() error {
			_, err := c.must(ctx, "provider", local, http.MethodPost, "/v1/providers", map[string]any{
				"id": "mine", "name": "Mine", "base_url": up.URL(), "api_key": "sk-local-own", "execution_mode": "server",
				"supported_formats": []string{"openai"}}, http.StatusCreated)
			return err
		},
		func() error {
			_, err := c.must(ctx, "agent", local, http.MethodPost, "/v1/agents", map[string]any{
				"name": "Old", "system_prompt": "You are old.", "model": scenario.Model, "thinking": "high", "tools": []string{}},
				http.StatusCreated)
			return err
		},
		func() error {
			body := map[string]any{"runId": "run-pic", "messages": []any{map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "Look " + fakeup.Marker("pic")},
				map[string]any{"type": "binary", "mimeType": "image/png", "data": pngBase64}}}},
				"forwardedProps": map[string]any{"model": scenario.Model, "mode": "chat"}}
			t, s, err := c.chat(ctx, "pic", local, body)
			w.add("pic", local, t, s)
			return err
		},
		func() error {
			t, s, err := c.chat(ctx, "chat", local, chatBody("run-local", "Plan the trip "+fakeup.Marker("local")))
			w.add("chat", local, t, s)
			return err
		},
		func() error {
			h, err := c.must(ctx, "chat history", local, http.MethodGet, "/v1/sessions/"+w.sessions["chat"], nil)
			if err != nil {
				return err
			}
			body := chatBody("run-local-branch", "Plan it cheaper "+fakeup.Marker("local"))
			body["threadId"], body["branchParentMessageId"] = w.trees["chat"], messageID(h, 0)
			t, s, err := c.chat(ctx, "branch", local, body)
			w.add("branch", local, t, s)
			return err
		},
		func() error {
			t, s, err := c.chat(ctx, "long", local, chatBody("run-local-long-cut", "Write a long story "+fakeup.Marker("long")))
			w.add("long", local, t, s)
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

func localReplies(up *fakeup.Server) {
	up.Push("pic", fakeup.Reply{Text: "a pixel"})
	up.Push("local", fakeup.Reply{Text: "a plan"}, fakeup.Reply{Text: "a cheaper plan"})
	up.Push("long", fakeup.Reply{Text: "once upon", FinishReason: "length"})
}

// olderReleaseSQL takes the database back to the shapes of an older
// release, the ones the old backfills were written for: branches without
// their own pin, focus, mount, activity time, memory and origin; messages
// without a mode; trees owned by "anonymous" and focused by
// focused_container_id; a thinking switch; providers without endpoints
// and inline images; usage without names, cache writes and credits.
func olderReleaseSQL(w *written) []string {
	return []string{
		`UPDATE session_trees t SET pinned = true WHERE id = '` + w.trees["chat"] + `'`,
		`ALTER TABLE sessions DROP COLUMN pinned, DROP COLUMN focused_environment_id, DROP COLUMN mounted_machine_id,
			DROP COLUMN updated_at, DROP COLUMN memory_source_id, DROP COLUMN memory_mode, DROP COLUMN memory_context,
			DROP COLUMN origin_kind, DROP COLUMN parent_tree_id, DROP COLUMN parent_session_id, DROP COLUMN root_tree_id,
			DROP COLUMN spawn_depth, DROP COLUMN spawned_by_tool_call_id, DROP COLUMN spawned_by_agent_id,
			DROP COLUMN spawned_by_agent_name, DROP COLUMN spawn_task, DROP COLUMN marked_unread`,
		`ALTER TABLE messages DROP COLUMN mode`,
		`ALTER TABLE session_trees RENAME COLUMN focused_environment_id TO focused_container_id`,
		`UPDATE session_trees SET user_id = 'anonymous'`,
		`ALTER TABLE agents ALTER COLUMN thinking TYPE boolean USING CASE thinking WHEN 'high' THEN true WHEN 'off' THEN false END`,
		`ALTER TABLE providers DROP COLUMN endpoints, DROP COLUMN inline_images`,
		`ALTER TABLE usage_events DROP COLUMN user_name, DROP COLUMN cache_write_tokens, DROP COLUMN credits`,
	}
}

// memoryFile is a memory root file in the old file store under the
// auth-off user's space.
func memoryFile(blobDir string) error {
	p := filepath.Join(blobDir, "u", ".agents", "memories", "memory_summary.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte("v1\n## User Profile\nlikes trips\n"), 0o644)
}
