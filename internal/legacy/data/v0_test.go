package data_test

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/legacy/app"
	"github.com/mochyai/mochy/internal/legacy/data"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

//go:embed testdata/v0_tables.sql
var v0Tables string

const alice = "310492837465019283"

// v0DB is a database with the old system's tables as its Migrate left
// them, rows of two users, then stmts, and the reader on it.
func v0DB(t *testing.T, stmts ...string) *data.V0 {
	t.Helper()
	dsn := matrix.PGDatabase(t)
	db, err := pg.Open(t.Context(), dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all := append([]string{v0Tables, rows}, stmts...)
	if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		for _, s := range all {
			if _, err := query.Of(tx).Exec(s); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	src, err := pg.OpenSource(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = src.Close() })
	v, err := data.Open(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// rows are what the old server writes for alice and the auth-off user.
const rows = `
INSERT INTO session_trees (id, user_id, title, created_at) VALUES
	('tree_a', '` + alice + `', 'Hello', '2026-01-02T03:04:05Z'), ('tree_gone', '` + alice + `', 'Gone', now()),
	('tree_l', '', 'Local', '2026-01-02T03:04:06Z');
UPDATE session_trees SET deleted_at = now() WHERE id = 'tree_gone';
INSERT INTO sessions (id, tree_id, memory_source_id, memory_context, pinned, marked_unread, created_at) VALUES
	('session_a', 'tree_a', 'src-a', '["likes tea"]', true, true, '2026-01-02T03:04:05Z'),
	('session_b', 'tree_a', 'src-b', 'null', false, false, '2026-01-02T03:04:07Z'),
	('session_l', 'tree_l', 'src-l', NULL, false, false, '2026-01-02T03:04:06Z');
UPDATE sessions SET parent_message_id = 1 WHERE id = 'session_b';
INSERT INTO messages (id, session_id, parent_id, role, model, mode, agent_id, message_data, created_at) VALUES
	(1, 'session_a', NULL, 'user', 'm', NULL, NULL, '{"role":"user","content":"hi"}', '2026-01-02T03:04:05Z'),
	(2, 'session_a', 1, 'assistant', 'up', 'agent', 'agent_a', '{"role":"assistant","content":"hello"}', '2026-01-02T03:04:06Z'),
	(3, 'session_l', NULL, 'assistant', NULL, 'agent', 'agent_common', '{"role":"assistant","content":"local"}', '2026-01-02T03:04:07Z');
INSERT INTO context_artifacts (id, session_id, kind, message_data) VALUES (7, 'session_a', 'summary', '{"role":"user","content":"sum"}');
INSERT INTO context_manifest (session_id, segments, high_water_message_id) VALUES
	('session_a', '[{"type":"raw","lo":1,"hi":1}]', 1),
	('session_a', '[{"type":"artifact","artifact_id":7},{"type":"raw","lo":2,"hi":2}]', 2);
INSERT INTO conversation_runs (run_id, tree_id, session_id, status, final_message_id, stop, started_at) VALUES
	('run-1', 'tree_a', 'session_a', 'succeeded', 2, NULL, '2026-01-02T03:04:05Z'),
	('run-2', 'tree_a', 'session_a', 'failed', 2, '{"kind":"exhausted"}', '2026-01-02T03:04:08Z');
INSERT INTO conversation_run_reads (user_id, run_id) VALUES ('` + alice + `', 'run-1');
INSERT INTO agents (id, name, created_by, system_prompt, model, thinking, tools, skills, position, created_at, updated_at) VALUES
	('agent_a', 'A', '` + alice + `', 'p', 'm', 'high', '["runner"]', NULL, 1, now(), now()),
	('agent_common', 'common', '', 'p', NULL, NULL, '["agent"]', 'null', 0, now(), now());
INSERT INTO providers (id, user_id, name, enabled, base_url, supported_formats, position, created_at, updated_at) VALUES
	('mine', '` + alice + `', 'Mine', true, 'https://up.example', '["openai"]', 1, now(), now()),
	('nokey', '` + alice + `', 'No key', false, 'https://up.example', '["openai","anthropic"]', 0, now(), now());
INSERT INTO provider_api_keys (user_id, provider_id, encrypted_key, updated_at) VALUES ('` + alice + `', 'mine', '\xdeadbeef', now());
INSERT INTO provider_model_bindings (user_id, provider_id, model_id, override_api_id, supported_formats) VALUES
	('` + alice + `', 'mine', 'm', 'up', '["openai"]');
INSERT INTO user_model_catalogs (user_id, models, updated_at) VALUES ('` + alice + `', '[{"id":"m","name":"M"}]', now());
INSERT INTO user_preferences (user_id, prefs, updated_at) VALUES ('` + alice + `', '{"memory_enabled":true}', now());
INSERT INTO user_channel_positions (user_id, provider_id, position) VALUES ('` + alice + `', 'managed:x', 2);
INSERT INTO usage_events (user_id, user_name, model, source, provider_id, prompt_tokens, completion_tokens, cached_tokens,
	cache_write_tokens, total_tokens, credits, latency_ms, success, agent_name, created_at) VALUES
	('` + alice + `', 'Al', 'm', 'byok', 'mine', 10, 3, 4, 1, 13, 0, 5, true, NULL, '2026-01-02T03:04:05Z');
INSERT INTO channel_credits (provider_id, user_id, balance) VALUES ('managed:x', '` + alice + `', 77);
INSERT INTO memory_stage1_outputs (user_id, thread_id, source_updated_at, raw_memory, rollout_summary, rollout_slug, generated_at, usage_count)
	VALUES ('` + alice + `', 'src-a', 5, '', 'tea', 'tea', 6, 2);
INSERT INTO memory_stage1_progress (user_id, thread_id, watermark) VALUES ('` + alice + `', 'src-a', 5);
INSERT INTO memory_consolidation_progress (user_id, max_thread_count, phase2_not_before) VALUES ('` + alice + `', 1, 9);
INSERT INTO conversation_import_receipts (user_id, source, idempotency_key, payload_hash, tree_id, session_id, message_ids) VALUES
	('` + alice + `', 'cli', 'k', 'h', 'tree_a', 'session_a', '[1,2]');
`

// The reader of a database in its latest shape: every user any table
// names, live trees only with their sessions, messages in id order, the
// latest compaction, runs with the user's acks, and each user's rows.
func TestReadLatestShape(t *testing.T) {
	ctx := context.Background()
	v := v0DB(t)
	users, err := v.Users(ctx)
	if err != nil || !slices.Equal(users, []string{"", alice}) {
		t.Fatalf("users %q, %v", users, err)
	}
	if n, err := v.MaxMessageID(ctx); n != 3 || err != nil {
		t.Fatalf("max id %d, %v", n, err)
	}
	trees, err := v.Trees(ctx, alice)
	if err != nil || len(trees) != 1 || trees[0].ID != "tree_a" || !trees[0].SessionPins || len(trees[0].Sessions) != 2 {
		t.Fatalf("trees %+v, %v", trees, err)
	}
	a, b := trees[0].Sessions[0], trees[0].Sessions[1]
	if !a.Pinned || !a.HasMemory || a.MemorySource != "src-a" || a.MemoryContext == nil || string(*a.MemoryContext) != `["likes tea"]` ||
		a.Origin != "user" || b.MemoryContext != nil || b.ParentMessageID == nil || *b.ParentMessageID != 1 {
		t.Fatalf("sessions %+v %+v", a, b)
	}
	ms, err := v.Messages(ctx, "tree_a")
	if err != nil || len(ms) != 2 || ms[1].Mode != "agent" || ms[1].AgentID != "agent_a" || ms[1].AgentName != "A" || ms[0].Mode != "" ||
		ms[0].AgentName != "" || *ms[1].ParentID != 1 || string(ms[0].Data) != `{"role": "user", "content": "hi"}` {
		t.Fatalf("messages %+v, %v", ms, err)
	}
	// The agent's name is joined whoever made it, as the old history did.
	if local, _ := v.Messages(ctx, "tree_l"); len(local) != 1 || local[0].AgentName != "common" {
		t.Fatalf("auth-off tree's messages %+v", local)
	}
	c, err := v.Compaction(ctx, "session_a")
	if err != nil || c == nil || c.HighWater != 2 || len(c.Artifacts) != 1 {
		t.Fatalf("compaction %+v, %v", c, err)
	}
	runs, unread, err := v.Runs(ctx, alice, "tree_a")
	if err != nil || len(runs) != 2 || !runs[0].Read || runs[1].Read || runs[1].Stop == nil || runs[0].Final != 2 ||
		!slices.Equal(unread, []string{"session_a"}) {
		t.Fatalf("runs %+v %v, %v", runs, unread, err)
	}
	agents, _ := v.Agents(ctx, alice)
	if len(agents) != 1 || *agents[0].Thinking != "high" || !slices.Equal(agents[0].Tools, []string{"runner"}) {
		t.Fatalf("agents %+v", agents)
	}
	common, _ := v.Agents(ctx, "")
	if len(common) != 1 || common[0].ID != "agent_common" || common[0].Thinking != nil || common[0].Skills != nil {
		t.Fatalf("auth-off agents %+v", common)
	}
	ch, err := v.Channels(ctx, alice)
	if err != nil || len(ch.Providers) != 2 || ch.Providers[0].ID != "nokey" || ch.Providers[0].SealedKey != nil ||
		string(ch.Providers[1].SealedKey) != "\xde\xad\xbe\xef" || !slices.Equal(ch.Providers[0].Formats, []string{"openai", "anthropic"}) ||
		ch.Providers[1].ExecutionMode != "server" || string(ch.Providers[1].Endpoints) != "{}" || len(ch.Bindings) != 1 ||
		ch.Bindings[0].Override != "up" || ch.Catalog == nil || len(ch.Positions) != 1 {
		t.Fatalf("channels %+v, %v", ch, err)
	}
	if none, _ := v.Channels(ctx, ""); none.Catalog != nil || len(none.Providers) != 0 {
		t.Fatalf("a user without rows: %+v", none)
	}
	usage, _ := v.Usage(ctx, alice)
	if len(usage) != 1 || usage[0].UserName != "Al" || usage[0].CacheWrite != 1 || usage[0].Provider != "mine" || !usage[0].Success {
		t.Fatalf("usage %+v", usage)
	}
	credits, _ := v.Credits(ctx, alice)
	mem, _ := v.Memory(ctx, alice)
	rcs, _ := v.Receipts(ctx, alice)
	prefs, _ := v.Preferences(ctx, alice)
	if len(credits) != 1 || credits[0].Balance != 77 || len(mem.Outputs) != 1 || *mem.Outputs[0].UsageCount != 2 ||
		mem.Watermarks["src-a"] != 5 || mem.NotBefore != 9 || len(rcs) != 1 || !slices.Equal(rcs[0].MessageIDs, []int64{1, 2}) ||
		string(prefs) != `{"memory_enabled": true}` {
		t.Fatalf("credits %+v memory %+v receipts %+v prefs %s", credits, mem, rcs, prefs)
	}
}

// An older release's database: branches without their own pin, memory and
// origin columns; messages without a mode; trees owned by "anonymous"; a
// thinking switch; providers and usage without their later columns; no
// run, memory or credit tables. Each reads as the default it was added
// with, so the import reads it as the old backfills left it.
func TestReadOlderReleaseShape(t *testing.T) {
	ctx := context.Background()
	v := v0DB(t,
		`UPDATE session_trees SET pinned = true WHERE id = 'tree_l'`,
		`ALTER TABLE sessions DROP COLUMN pinned, DROP COLUMN memory_source_id, DROP COLUMN memory_mode, DROP COLUMN memory_context,
			DROP COLUMN origin_kind, DROP COLUMN marked_unread`,
		`ALTER TABLE messages DROP COLUMN mode`,
		`UPDATE session_trees SET user_id = 'anonymous' WHERE user_id = ''`,
		`ALTER TABLE agents ALTER COLUMN thinking TYPE boolean USING CASE thinking WHEN 'high' THEN true WHEN 'off' THEN false END`,
		`ALTER TABLE providers DROP COLUMN endpoints, DROP COLUMN inline_images, DROP COLUMN execution_mode`,
		`ALTER TABLE usage_events DROP COLUMN user_name, DROP COLUMN cache_write_tokens`,
		`DROP TABLE conversation_run_reads, conversation_runs, channel_credits, memory_stage1_outputs, memory_stage1_progress,
			memory_consolidation_progress, context_manifest, context_artifacts, user_channel_positions`)
	users, _ := v.Users(ctx)
	if !slices.Equal(users, []string{"", alice}) {
		t.Fatalf("users %q", users)
	}
	trees, err := v.Trees(ctx, "")
	if err != nil || len(trees) != 1 || trees[0].ID != "tree_l" || trees[0].SessionPins || !trees[0].Pinned {
		t.Fatalf("auth-off trees %+v, %v", trees, err)
	}
	s := trees[0].Sessions[0]
	if s.HasMemory || s.Origin != "user" || s.MemoryMode != "enabled" {
		t.Fatalf("session %+v", s)
	}
	ms, _ := v.Messages(ctx, "tree_a")
	if ms[1].Mode != "" || ms[1].AgentID != "agent_a" {
		t.Fatalf("messages %+v", ms)
	}
	agents, _ := v.Agents(ctx, alice)
	if len(agents) != 1 || agents[0].Thinking == nil || *agents[0].Thinking != "true" {
		t.Fatalf("agents %+v", agents)
	}
	ch, err := v.Channels(ctx, alice)
	if err != nil || ch.Providers[1].ExecutionMode != "server" || string(ch.Providers[1].Endpoints) != "{}" || ch.Providers[1].InlineImages ||
		ch.Positions != nil {
		t.Fatalf("channels %+v, %v", ch, err)
	}
	usage, _ := v.Usage(ctx, alice)
	if usage[0].UserName != "" || usage[0].CacheWrite != 0 {
		t.Fatalf("usage %+v", usage)
	}
	runs, unread, err := v.Runs(ctx, alice, "tree_a")
	c, cerr := v.Compaction(ctx, "session_a")
	credits, _ := v.Credits(ctx, alice)
	mem, merr := v.Memory(ctx, alice)
	if err != nil || runs != nil || unread != nil || c != nil || cerr != nil || credits != nil || mem.Outputs != nil || merr != nil {
		t.Fatalf("absent tables: runs %v %v %v, compaction %v %v, credits %v, memory %+v %v", runs, unread, err, c, cerr, credits, mem, merr)
	}
}

// A database without the old tables is not the old system's.
func TestOpenRefusesAnotherDatabase(t *testing.T) {
	dsn := matrix.PGDatabase(t)
	src, err := pg.OpenSource(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := data.Open(t.Context(), src); err == nil {
		t.Fatal("opened a database without the old tables")
	}
}

// The old file store: an object is the file at its key, its sidecar is
// not an object, a key outside the store names nothing.
func TestDirBlobs(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("u/a/.agents/memories/memory_summary.md", "v1")
	write("u/a/.agents/memories/memory_summary.md.attrs", "{}")
	write("u/a/images/uploaded/x.png", "png")
	b := data.DirBlobs{Root: root}
	ctx := context.Background()
	if got, err := b.Get(ctx, "u/a/images/uploaded/x.png"); err != nil || string(got) != "png" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	for _, k := range []string{"u/a/missing.png", "../etc/passwd", "u/a/.agents/memories/memory_summary.md.attrs"} {
		if _, err := b.Get(ctx, k); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Get(%q): %v", k, err)
		}
	}
	keys, err := b.List(ctx, "u/a/.agents/memories/")
	if err != nil || !slices.Equal(keys, []string{"u/a/.agents/memories/memory_summary.md"}) {
		t.Fatalf("List = %q, %v", keys, err)
	}
	if keys, err := (data.DirBlobs{Root: filepath.Join(root, "none")}).List(ctx, ""); err != nil || keys != nil {
		t.Fatalf("a missing store lists %q, %v", keys, err)
	}
	if _, err := (data.NoBlobs{}).Get(ctx, "u/a/x"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("NoBlobs: %v", err)
	}
	var _ app.V0Blobs = b
}

// bucket is an old object store in memory: objects as the old system
// wrote them, with nothing but their bytes.
type bucket map[string]string

func (b bucket) GetForeign(_ context.Context, key string) (io.ReadCloser, error) {
	if err := blob.ValidKey(key); err != nil {
		return nil, err
	}
	s, ok := b[key]
	if !ok {
		return nil, blob.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(s)), nil
}

func (b bucket) List(_ context.Context, prefix string) iter.Seq2[blob.ListEntry, error] {
	return func(yield func(blob.ListEntry, error) bool) {
		for _, k := range slices.Sorted(maps.Keys(b)) {
			if strings.HasPrefix(k, prefix) && !yield(blob.ListEntry{Key: k, Size: int64(len(b[k]))}, nil) {
				return
			}
		}
	}
}

// The old object store: an object is read as stored, a missing or invalid
// key names nothing, a listing is the keys under the prefix.
func TestStoreBlobs(t *testing.T) {
	b := data.StoreBlobs{Store: bucket{"u/a/images/uploaded/x.png": "png", "u/a/.agents/memories/m.md": "m"}}
	ctx := context.Background()
	if got, err := b.Get(ctx, "u/a/images/uploaded/x.png"); err != nil || string(got) != "png" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	for _, k := range []string{"u/a/missing.png", "../etc/passwd"} {
		if _, err := b.Get(ctx, k); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Get(%q): %v", k, err)
		}
	}
	keys, err := b.List(ctx, "u/a/.agents/memories/")
	if err != nil || !slices.Equal(keys, []string{"u/a/.agents/memories/m.md"}) {
		t.Fatalf("List = %q, %v", keys, err)
	}
}
