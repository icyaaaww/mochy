package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func memoryOn() Options {
	cfg := memorydomain.DefaultConfig()
	cfg.Enabled = true
	return Options{Memory: cfg}
}

// The memory routes exist only where memory is on, as the old router
// mounted them.
func TestCompatMemoryRoutesOnlyWhenOn(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		for _, rt := range []struct{ method, path string }{{http.MethodGet, "/api/v1/memories/readiness"}, {http.MethodDelete, "/api/v1/memories"}} {
			if code, isFallback := fallback(t, p, rt.method, rt.path, ""); !isFallback {
				t.Fatalf("%s %s = %d with memory off, want the fallback 404", rt.method, rt.path, code)
			}
		}
	})
}

// The capabilities say whether memory is on, so a client never has to read a
// missing route as "off": off, memory is false and its sections are not served;
// on, memory is true and they are.
func TestCapabilitiesMemoryMatchesItsRoutes(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		for _, on := range []bool{false, true} {
			opt, want := Options{}, http.StatusNotFound
			if on {
				opt, want = memoryOn(), http.StatusOK
			}
			p := newCompatProcWith(t, db, opt)
			var caps struct {
				Memory *bool `json:"memory"`
			}
			p.call(http.MethodGet, "/api/capabilities", nil, http.StatusOK, &caps)
			if caps.Memory == nil {
				t.Fatalf("memory on=%v: capabilities has no memory field", on)
			}
			if *caps.Memory != on {
				t.Fatalf("memory on=%v: capabilities.memory = %v", on, *caps.Memory)
			}
			p.call(http.MethodGet, "/api/memory/sections", nil, want, nil)
		}
	})
}

// Readiness is the caller's: not ready before any consolidation, the
// threshold defaults to 20 and is bounded to 1-4096; a reset of nothing
// succeeds.
func TestCompatMemoryReadinessAndReset(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProcWith(t, db, memoryOn())
		var got struct {
			Ready          bool `json:"ready"`
			MaxThreadCount int  `json:"max_thread_count"`
			ValidSummary   bool `json:"valid_summary"`
		}
		p.call(http.MethodGet, "/api/v1/memories/readiness", nil, http.StatusOK, &got)
		if got.Ready || got.MaxThreadCount != 0 || got.ValidSummary {
			t.Fatalf("readiness %+v", got)
		}
		for _, q := range []string{"0", "4097", "x"} {
			p.call(http.MethodGet, "/api/v1/memories/readiness?min_consolidated_threads="+q, nil, http.StatusBadRequest, nil)
		}
		p.call(http.MethodGet, "/api/v1/memories/readiness?min_consolidated_threads=1", nil, http.StatusOK, &got)
		p.call(http.MethodDelete, "/api/v1/memories", nil, http.StatusNoContent, nil)
	})
}

// memoryCard is a valid topic card whose body is body, sourced from branch.
func memoryCard(t *testing.T, id, title, body string) string {
	t.Helper()
	raw, err := memorydomain.FormatCard(memorydomain.Card{ID: id, Title: title, Summary: title,
		Origin: memorydomain.OriginBackground, UpdatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// librarianWrite is a librarian reply writing content at path, then its
// final reply, the source conversation's episode.
func librarianWrite(t *testing.T, path, content, episode string) []fakeoai.Reply {
	t.Helper()
	args, err := json.Marshal(map[string]string{"file_path": path, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	return []fakeoai.Reply{{ToolCalls: []fakeoai.ToolCall{{ID: "call_write", Name: "Write", Arguments: string(args)}}},
		fakeoai.Text(episode)}
}

// makeCursorsDueNow backdates pending memory_cursors so the fixed-window
// debounce is immediately elapsed in integration tests, then wakes maintenance
// through PUT /api/memory/settings.
func makeCursorsDueNow(t *testing.T, p *compatProc, db store.DB) {
	t.Helper()
	past := time.Now().UTC().Add(-time.Minute)
	if err := db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE memory_cursors SET due_at = ? WHERE due_at IS NOT NULL`, past)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p.call(http.MethodPut, "/api/memory/settings", map[string]any{"enabled": true}, http.StatusOK, nil)
}

type memoryProgress struct {
	upTo, episodes, maintTrees, liveMaint int64
}

func readMemoryProgress(db store.DB) (memoryProgress, error) {
	var m memoryProgress
	err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
		q := query.Of(h)
		if err := q.QueryRow(`SELECT COALESCE(MAX(branch_up_to_seq), 0) FROM memory_cursors`).Scan(&m.upTo); err != nil {
			return err
		}
		if err := q.QueryRow(`SELECT count(*) FROM branch_episodes`).Scan(&m.episodes); err != nil {
			return err
		}
		if err := q.QueryRow(`SELECT count(*) FROM activity_trees`).Scan(&m.maintTrees); err != nil {
			return err
		}
		return q.QueryRow(`SELECT count(*) FROM conv_branches WHERE deleted = ?`, false).Scan(&m.liveMaint)
	})
	return m, err
}

// Once a branch's fixed-window debounce elapses, it is extracted by one hidden
// librarian run on the worker: the run gets the minimal pure-pull ReadSession
// coordinates and the memory root's file tools (no question tool, sessions
// tools on top), writes a card with Write straight into cloud space, and
// advances the cursor without writing retired branch_episodes. The global
// summary routes to the card, and the librarian's tree is listed nowhere and
// deleted after the run.
func TestMemoryLibrarianExtractsOnWorker(t *testing.T) {
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		cardPath := "space:/" + memorydomain.CloudRoot + "/" + memorydomain.GlobalCardsPrefix + "indent.md"
		up := fakeoai.New(t, fakeoai.Text("noted"))
		up.Enqueue(librarianWrite(t, cardPath, memoryCard(t, "c-indent", "Indentation", "The user indents with tabs."),
			"Saved indentation preference card.")...)
		p := newCompatProcWith(t, db, memoryOn())
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/memory/settings", map[string]any{"enabled": true, "model": p.model.ID}, http.StatusOK, nil)
		p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-mem", "", "I always indent with tabs."))).rest()
		makeCursorsDueNow(t, p, db)

		testkit.EventuallyNoError(t, "the librarian run to settle", testkit.Patience, func() error {
			m, err := readMemoryProgress(db)
			if err != nil {
				return err
			}
			if m.upTo < 2 || m.episodes != 0 || m.liveMaint != 1 || m.maintTrees != 1 {
				return fmt.Errorf("progress %+v, want cursor moved, 0 episodes, and only the user's branch left\n%s", m, memoryDiagnostics(db))
			}
			return nil
		})
		reqs := up.ChatRequests()
		if len(reqs) != 3 {
			t.Fatalf("upstream requests = %d, want chat + two librarian rounds", len(reqs))
		}
		lib := string(reqs[1].Body)
		for _, want := range []string{"ReadSession(", "includeContext: true", `"name":"Write"`, `"name":"ListSessions"`, `"name":"ReadSession"`, "memory librarian"} {
			if !strings.Contains(lib, want) {
				t.Fatalf("librarian request lacks %q: %.2000s", want, lib)
			}
		}
		if strings.Contains(lib, "I always indent with tabs.") {
			t.Fatalf("pure-pull librarian request unexpectedly pushed conversation transcript inline: %.2000s", lib)
		}
		if strings.Contains(lib, "AskUserQuestion") || strings.Contains(lib, `"name":"exec_command"`) || strings.Contains(lib, `"name":"Agent"`) || strings.Contains(lib, `"name":"SendMessage"`) {
			t.Fatalf("librarian request offers a tool a hidden run cannot use: %.2000s", lib)
		}
		testkit.EventuallyNoError(t, "the card and the summary routing to it", testkit.Patience, func() error {
			var cards, summaries int64
			err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
				q := query.Of(h)
				if err := q.QueryRow(`SELECT count(*) FROM files_entries WHERE path = ?`,
					memorydomain.CloudRoot+"/"+memorydomain.GlobalCardsPrefix+"indent.md").Scan(&cards); err != nil {
					return err
				}
				return q.QueryRow(`SELECT count(*) FROM files_entries WHERE path = ?`,
					memorydomain.CloudRoot+"/"+memorydomain.GlobalSummaryRelPath).Scan(&summaries)
			})
			if err != nil {
				return err
			}
			if cards != 1 || summaries != 1 {
				return fmt.Errorf("card %d summary %d, want 1 and 1", cards, summaries)
			}
			return nil
		})
	})
}

// A memory model the owner picks by its catalog name runs the librarian
// under the model's catalog id; a model the catalog lacks is refused.
func TestMemoryModelChosenByNameRunsTheLibrarian(t *testing.T) {
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		cardPath := "space:/" + memorydomain.CloudRoot + "/" + memorydomain.GlobalCardsPrefix + "tabs.md"
		up := fakeoai.New(t, fakeoai.Text("noted"))
		up.Enqueue(librarianWrite(t, cardPath, memoryCard(t, "c-tabs", "Tabs", "The user indents with tabs."),
			"The user stated an indentation preference.")...)
		p := newCompatProcWith(t, db, memoryOn())
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/memory/settings", map[string]any{"model": "no-such-model"}, http.StatusBadRequest, nil)
		var got struct {
			Model string `json:"model"`
		}
		p.call(http.MethodPut, "/api/memory/settings", map[string]any{"enabled": true, "model": "Fake"}, http.StatusOK, &got)
		if got.Model != "Fake" {
			t.Fatalf("saved model = %q, want the name as chosen", got.Model)
		}
		p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-name", "", "I always indent with tabs."))).rest()
		makeCursorsDueNow(t, p, db)
		testkit.EventuallyNoError(t, "the librarian run to settle", testkit.Patience, func() error {
			m, err := readMemoryProgress(db)
			if err != nil {
				return err
			}
			if m.upTo < 2 || m.episodes != 0 {
				return fmt.Errorf("progress %+v, want the cursor moved and 0 episodes\n%s", m, memoryDiagnostics(db))
			}
			return nil
		})
	})
}

// With MemoryDir set and cloud space disabled, the memory root is the host
// directory: the run's epoch carries its global summary and host path with no
// cloud guidance, the librarian writes its card there through the confined
// host world (no files_entries rows), DELETE /v1/memories empties it, and an
// authenticated (multi-user) deployment refuses a flat host directory.
func TestMemoryLocalDirWiringAndAuthGuard(t *testing.T) {
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		memDir := filepath.Join(t.TempDir(), "memories")
		if err := os.MkdirAll(filepath.Join(memDir, memorydomain.GlobalDir), 0o700); err != nil {
			t.Fatal(err)
		}
		summaryPath := filepath.Join(memDir, memorydomain.GlobalSummaryRelPath)
		if err := os.WriteFile(summaryPath, []byte("Prefer spaces.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cardPath := filepath.Join(memDir, memorydomain.GlobalCardsPrefix+"indent.md")
		cfg := memorydomain.DefaultConfig()
		cfg.Enabled = true
		cfg.ConsolidationModel = "Fake"
		up := fakeoai.New(t, fakeoai.Text("local reply"))
		up.Enqueue(librarianWrite(t, cardPath, memoryCard(t, "c-indent", "Indentation", "The user indents with tabs."),
			"Saved indentation preference card.")...)
		p := newCompatProcWith(t, db, Options{Memory: cfg, MemoryDir: memDir, DisableCloudSpace: true})
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/v1/preferences", map[string]any{"memory_enabled": true}, http.StatusOK, nil)
		p.call(http.MethodPost, "/api/agents", map[string]any{"id": "no-files", "spec": map[string]any{"name": "no-files",
			"instructions": "test", "model": p.model.ID, "mode": "agent", "tool_groups": []string{}, "skills": []string{}}},
			http.StatusCreated, nil)
		turn := p.chat("run-local-1", "", "I always indent with tabs.")
		turn["forwardedProps"] = map[string]any{"agent": "no-files", "mode": "agent"}
		p.open(p.request(http.MethodPost, "/api/v1/chat", turn)).rest()
		makeCursorsDueNow(t, p, db)

		// An agent run without file tools reads the summary and is told it
		// cannot open the memory files.
		body := string(up.ChatRequests()[0].Body)
		if !strings.Contains(body, "Prefer spaces.") || !strings.Contains(body, "cannot open memory files") {
			t.Fatalf("local memory epoch lacks the host summary or the read-only note: %.2000s", body)
		}
		if strings.Contains(body, "cloud_pull") || strings.Contains(body, "space:/") {
			t.Fatalf("local memory epoch leaked cloud guidance: %.2000s", body)
		}
		testkit.EventuallyNoError(t, "the librarian's card on the host", testkit.Patience, func() error {
			if _, err := os.Stat(cardPath); err != nil {
				return err
			}
			m, err := readMemoryProgress(db)
			if err != nil {
				return err
			}
			if m.upTo < 2 || m.episodes != 0 {
				return fmt.Errorf("progress %+v, want the cursor moved and 0 episodes", m)
			}
			var cloudRows int64
			if err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
				return query.Of(h).QueryRow(`SELECT count(*) FROM files_entries`).Scan(&cloudRows)
			}); err != nil {
				return err
			}
			if cloudRows != 0 {
				return fmt.Errorf("files_entries = %d, want 0 when MemoryDir is set", cloudRows)
			}
			return nil
		})

		p.call(http.MethodDelete, "/api/v1/memories", nil, http.StatusNoContent, nil)
		for _, gone := range []string{cardPath, summaryPath} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("file %s still exists after reset: %v", gone, err)
			}
		}

		authPlan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "compat-root")
		authPlan.Identity = hostdomain.IdentityOIDC
		if _, err := buildStack(t.Context(), db, testKeys(t), authPlan, catalogWith(nil), Options{Memory: cfg, MemoryDir: memDir}); err == nil {
			t.Fatal("buildStack accepted MemoryDir with authenticated identity, want error")
		}
	})
}

// The old client's default conversation is a chat: with memory on and a
// summary on disk, its request carries no memory at all, while an agent
// conversation beside it reads the summary.
func TestCompatDefaultChatReadsNoMemory(t *testing.T) {
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		memDir := filepath.Join(t.TempDir(), "memories")
		if err := os.MkdirAll(filepath.Join(memDir, memorydomain.GlobalDir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(memDir, memorydomain.GlobalSummaryRelPath), []byte("Prefer spaces.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := memorydomain.DefaultConfig()
		cfg.Enabled = true
		up := fakeoai.New(t, fakeoai.Text("chat reply"), fakeoai.Text("agent reply"))
		p := newCompatProcWith(t, db, Options{Memory: cfg, MemoryDir: memDir, DisableCloudSpace: true})
		p.start()
		p.configure(up)
		p.call(http.MethodPut, "/api/v1/preferences", map[string]any{"memory_enabled": true}, http.StatusOK, nil)
		p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-chat-1", "", "Which indentation do I prefer?"))).rest()

		body := string(up.ChatRequests()[0].Body)
		for _, leak := range []string{"Prefer spaces.", "cannot open memory files", "Memory root", memorydomain.AvailableSectionsHeading} {
			if strings.Contains(body, leak) {
				t.Fatalf("default chat request carries memory (%q): %.2000s", leak, body)
			}
		}

		p.call(http.MethodPost, "/api/agents", map[string]any{"id": "no-files", "spec": map[string]any{"name": "no-files",
			"instructions": "test", "model": p.model.ID, "mode": "agent", "tool_groups": []string{}, "skills": []string{}}},
			http.StatusCreated, nil)
		turn := p.chat("run-agent-1", "", "Which indentation do I prefer?")
		turn["forwardedProps"] = map[string]any{"agent": "no-files", "mode": "agent"}
		p.open(p.request(http.MethodPost, "/api/v1/chat", turn)).rest()
		if body := string(up.ChatRequests()[1].Body); !strings.Contains(body, "Prefer spaces.") {
			t.Fatalf("agent request lacks the summary: %.2000s", body)
		}
	})
}

// memoryDiagnostics lists memory's work items, cursors and state, for a
// failure message.
func memoryDiagnostics(db store.DB) string {
	var b strings.Builder
	err := db.Read(context.Background(), func(_ context.Context, h store.Snapshot) error {
		q := query.Of(h)
		rows, err := q.Query(`SELECT kind, state, due, failures, payload FROM work_items WHERE kind LIKE 'memory.%' ORDER BY seq`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var kind string
			var state, due, failures int64
			var payload []byte
			if err := rows.Scan(&kind, &state, &due, &failures, &payload); err != nil {
				return err
			}
			fmt.Fprintf(&b, "item %s state=%d due=%d fail=%d %s\n", kind, state, due, failures, payload)
		}
		rows.Close()
		rows, err = q.Query(`SELECT branch_id, branch_up_to_seq, last_run_model, COALESCE(due_at,0), tainted, closed FROM memory_cursors`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var br, model string
			var up, due, tainted, closed int64
			if err := rows.Scan(&br, &up, &model, &due, &tainted, &closed); err != nil {
				return err
			}
			fmt.Fprintf(&b, "cursor %s up=%d model=%s due=%d t=%d c=%d\n", br, up, model, due, tainted, closed)
		}
		rows.Close()
		var active, lastTool string
		var fail int64
		if err := q.QueryRow(`SELECT active_run_id, last_tool_model, fail_count FROM memory_state`).Scan(&active, &lastTool, &fail); err != nil {
			fmt.Fprintf(&b, "state err %v\n", err)
		} else {
			fmt.Fprintf(&b, "state active=%q lastTool=%q fail=%d\n", active, lastTool, fail)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(&b, "debug err %v", err)
	}
	return b.String()
}
