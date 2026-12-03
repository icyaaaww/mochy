//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// oldRows is a tree of the old system, owned by the auth-off user: one
// user message and its answer.
const oldRows = `
INSERT INTO session_trees (id, user_id, title, created_at) VALUES
	('legacy-tree', '', 'Legacy chat', '2026-01-02T03:04:05Z');
INSERT INTO sessions (id, tree_id, memory_source_id, message_count, created_at) VALUES
	('legacy-branch', 'legacy-tree', 'src-legacy', 2, '2026-01-02T03:04:05Z');
INSERT INTO messages (id, session_id, parent_id, role, model, mode, message_data, created_at) VALUES
	(1, 'legacy-branch', NULL, 'user', NULL, NULL, '{"role":"user","content":"hi"}', '2026-01-02T03:04:05Z'),
	(2, 'legacy-branch', 1, 'assistant', 'm', 'chat', '{"role":"assistant","content":"legacy hello"}', '2026-01-02T03:04:06Z');
`

// A deployment that starts on a store imported from the old system's
// database (server import-v0): the imported tree is in the list, a message
// continues it, a fork branches beside it, and after a restart both
// branches have the same history the process served before.
func TestLegacyImportContinuesAndForks(t *testing.T) {
	t.Parallel()
	old := pgEngine.dsn(t)
	schema, err := os.ReadFile("../legacy/data/testdata/v0_tables.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pg.Open(t.Context(), old, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		for _, s := range []string{string(schema), oldRows} {
			if _, err := query.Of(tx).Exec(s); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	dsn, state := pgEngine.dsn(t), filepath.Join(t.TempDir(), "state")
	cmd := exec.Command(bins.server, "import-v0", "--new-root-key", "--", "--dsn", dsn, "--state-dir", state)
	cmd.Env = append(os.Environ(), "MOCHY_V0_DSN="+old, "MOCHY_ROOT_KEY="+rootKey)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("server import-v0: %v\n%s", err, out)
	}

	up := fakeoai.New(t)
	s := startServer(t, "server", dsn, state)
	preset := s.configure(up)

	// The imported tree is listed and keeps the old system's messages.
	if b, ok := s.activity()["legacy-branch"]; !ok || b.Tree != "legacy-tree" {
		t.Fatalf("the imported branch in the list = %+v", s.activity())
	}
	if got := texts(s.history("legacy-branch")); got != "hi|legacy hello" {
		t.Fatalf("the imported history = %q", got)
	}

	// The branch continues as any other.
	up.Enqueue(fakeoai.Text("continued"))
	cont := s.send("legacy-branch", preset, "more")
	if es := s.follow(cont, "").toEnd(t); text(es) != "continued" {
		t.Fatalf("the imported branch's next answer = %q", text(es))
	}
	hist := s.history("legacy-branch")
	if got := texts(hist); got != "hi|legacy hello|more|continued" {
		t.Fatalf("history after continuing = %q", got)
	}

	// A fork beside the answer becomes its own branch.
	up.Enqueue(fakeoai.Text("forked answer"))
	var f admission
	s.call(http.MethodPost, "/api/trees/legacy-tree/fork", map[string]any{"from": hist[len(hist)-1].Body.ID, "key": key(),
		"message": map[string]any{"content": "go fork"}, "agent": map[string]any{"preset_id": preset}},
		http.StatusAccepted, &f)
	if es := s.follow(f, "").toEnd(t); text(es) != "forked answer" {
		t.Fatalf("the fork's answer = %q", text(es))
	}
	if got := texts(s.history(f.Branch)); got != "hi|legacy hello|more|continued|go fork|forked answer" {
		t.Fatalf("the fork's history = %q", got)
	}

	// A restart on the same store serves the same two histories.
	before := map[string]string{"legacy-branch": historyRaw(s.client, "legacy-branch"), f.Branch: historyRaw(s.client, f.Branch)}
	s.terminate()
	restarted := startServer(t, "server-restarted", dsn, state)
	for branch, want := range before {
		if got := historyRaw(restarted.client, branch); got != want {
			t.Fatalf("branch %s after the restart:\n got %s\nwant %s", branch, got, want)
		}
	}
}

// historyRaw is branch's history as one string, entries in order.
func historyRaw(c *client, branch string) string {
	var b strings.Builder
	for _, e := range c.history(branch) {
		b.Write(e.Raw)
		b.WriteByte('\n')
	}
	return b.String()
}
