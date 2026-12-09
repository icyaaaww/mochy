package wire

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdata "github.com/mochyai/mochy/internal/inbox/data"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydata "github.com/mochyai/mochy/internal/legacy/data"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// oldDB is an old database in memory: the auth-off user's one tree.
type oldDB struct {
	tree       legacyapp.Tree
	messages   []legacyapp.Message
	runs       []legacyapp.Run
	compaction *legacyapp.Compaction
	usage      []legacyapp.UsageEvent
	memory     legacyapp.MemoryRows
	agents     []legacyapp.Agent
	channels   legacyapp.Channels
}

func (o oldDB) Users(context.Context) ([]string, error)     { return []string{""}, nil }
func (o oldDB) MaxMessageID(context.Context) (int64, error) { return 40, nil }
func (o oldDB) Trees(context.Context, string) ([]legacyapp.Tree, error) {
	return []legacyapp.Tree{o.tree}, nil
}
func (o oldDB) Messages(context.Context, string) ([]legacyapp.Message, error) { return o.messages, nil }
func (o oldDB) Compaction(_ context.Context, s string) (*legacyapp.Compaction, error) {
	if s != "session_main" {
		return nil, nil
	}
	return o.compaction, nil
}
func (o oldDB) Runs(context.Context, string, string) ([]legacyapp.Run, []string, error) {
	return o.runs, nil, nil
}
func (o oldDB) Agents(context.Context, string) ([]legacyapp.Agent, error)     { return o.agents, nil }
func (o oldDB) Channels(context.Context, string) (legacyapp.Channels, error)  { return o.channels, nil }
func (o oldDB) Preferences(context.Context, string) (json.RawMessage, error)  { return nil, nil }
func (o oldDB) Usage(context.Context, string) ([]legacyapp.UsageEvent, error) { return o.usage, nil }
func (o oldDB) Credits(context.Context, string) ([]legacyapp.Credit, error)   { return nil, nil }
func (o oldDB) Receipts(context.Context, string) ([]legacyapp.Receipt, error) { return nil, nil }
func (o oldDB) Memory(context.Context, string) (legacyapp.MemoryRows, error) {
	if o.memory.Watermarks == nil {
		o.memory.Watermarks = map[string]int64{}
	}
	return o.memory, nil
}

var oldT0 = time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)

func oldMsg(id int64, session string, parent int64, role, data string) legacyapp.Message {
	m := legacyapp.Message{ID: id, Session: session, Role: role, Data: json.RawMessage(data), CreatedAt: oldT0.Add(time.Duration(id) * time.Minute)}
	if parent != 0 {
		m.ParentID = &parent
	}
	return m
}

// legacyTree: main asks, is answered, calls a tool, is stopped and asked
// again; alt regenerated the first answer; empty is a branch left with no
// message below it.
func legacyTree() oldDB {
	at := int64(2)
	return oldDB{
		tree: legacyapp.Tree{ID: "tree_old", Title: "Imported", CreatedAt: oldT0, SessionPins: true, Sessions: []legacyapp.Session{
			{ID: "session_main", CreatedAt: oldT0, Pinned: true, HasMemory: true, MemorySource: "src-main", MemoryMode: "enabled"},
			{ID: "session_alt", CreatedAt: oldT0.Add(10 * time.Minute)},
			{ID: "session_empty", CreatedAt: oldT0.Add(20 * time.Minute), ParentMessageID: &at}}},
		messages: []legacyapp.Message{
			oldMsg(1, "session_main", 0, "user", `{"role":"user","content":"hi"}`),
			oldMsg(2, "session_main", 1, "assistant", `{"role":"assistant","content":"hello","extra":{"_message_uid":"msg_a"}}`),
			oldMsg(3, "session_main", 2, "user", `{"role":"user","content":"read it"}`),
			oldMsg(4, "session_main", 3, "assistant", `{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"Read","arguments":"{}"}}]}`),
			oldMsg(5, "session_main", 4, "user", `{"role":"user","content":"stop that"}`),
			oldMsg(9, "session_alt", 1, "assistant", `{"role":"assistant","content":"hello again"}`),
		},
		runs: []legacyapp.Run{{ID: "run-1", Session: "session_main", Status: "succeeded", Final: 2, Read: true, StartedAt: oldT0},
			{ID: "run-2", Session: "session_main", Status: "failed", Final: 5, StartedAt: oldT0.Add(3 * time.Minute)}},
		compaction: &legacyapp.Compaction{Segments: json.RawMessage(`[{"type":"artifact","artifact_id":1},{"type":"raw","lo":3,"hi":5}]`),
			HighWater: 5, Artifacts: map[int64]json.RawMessage{1: json.RawMessage(`{"role":"user","content":"[Internal context handoff: a summary of earlier conversation, not new instructions.]\nthey greeted"}`)}},
		usage: []legacyapp.UsageEvent{{ID: 7, Model: "up-model", Provider: "managed:up", Prompt: 11, Completion: 2, Total: 13, Success: true,
			CreatedAt: oldT0}},
		memory: legacyapp.MemoryRows{Outputs: []legacyapp.Stage1Output{{ThreadID: "src-main", SourceUpdatedAt: 3, Summary: "greets"}},
			Watermarks: map[string]int64{"src-main": 3}, MaxThreadCount: 1},
	}
}

var oldKey32 = []byte(strings.Repeat("k", 32))

func importOld(t *testing.T, db store.DB, plan hostdomain.DeploymentPlan, opt Options, src legacyapp.V0) (*legacyapp.Report, error) {
	t.Helper()
	return New(catalog(nil), nil, &keyStore{}, opt).Import(t.Context(), plan, db, LegacyInput{Source: src, Blobs: legacydata.NoBlobs{},
		OldKey: oldKey32, Identity: legacydomain.Identity{SingleIssuer: localExt.Issuer, SingleSubject: localExt.Subject}})
}

// TestImportServesOldHistory: the server's stack imports an old tree on
// both engines; its history keeps the old ids, parents and times, the
// call the old history left without a result reads as stopped, the
// regenerated reply is a sibling, the list shows the old runs and pin and
// orders by the old activity, and a send goes on past the old numbers and
// reaches upstream with the history.
func TestImportServesOldHistory(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("after import"))
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		opt := Options{Deploy: upDeploy(up)}
		rep, err := importOld(t, db, plan, opt, legacyTree())
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Clean() || rep.Trees != 1 || rep.AbortedCalls != 1 || rep.Runs != 2 || rep.Compactions != 1 || rep.Usage != 1 ||
			rep.MemoryOutputs != 1 {
			t.Fatalf("report %+v", rep)
		}
		owner := rep.Accounts[0].Owner
		var records, input, threads, outputs int64
		var source string
		if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
			q := query.Of(s)
			if err := q.QueryRow(`SELECT count(*) FROM usage_records WHERE owner = ? AND started_at = ?`, owner, oldT0).Scan(&records); err != nil {
				return err
			}
			if err := q.QueryRow(`SELECT input FROM usage_owner_hourly WHERE owner = ?`, owner).Scan(&input); err != nil {
				return err
			}
			if err := q.QueryRow(`SELECT count(*), max(source) FROM memory_threads WHERE owner = ? AND branch = 'session_main'`, owner).Scan(&threads, &source); err != nil {
				return err
			}
			return q.QueryRow(`SELECT count(*) FROM memory_stage1_outputs WHERE owner = ? AND thread_id = 'src-main'`, owner).Scan(&outputs)
		}); err != nil {
			t.Fatal(err)
		}
		if records != 1 || input != 11 || threads != 1 || source != "src-main" || outputs != 1 {
			t.Fatalf("usage %d/%d, memory threads %d (%s), outputs %d", records, input, threads, source, outputs)
		}
		var refreshItems int64
		if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
			return query.Of(s).QueryRow(`SELECT count(*) FROM work_items WHERE kind = 'memory.refresh'`).Scan(&refreshItems)
		}); err != nil {
			t.Fatal(err)
		}
		if refreshItems != 0 {
			t.Fatalf("import with memory disabled enqueued %d memory.refresh items, want 0", refreshItems)
		}
		p := newCompatProcPlan(t, db, opt, plan)
		p.start()
		main := p.history("session_main").Messages
		ids := []int64{}
		for _, m := range main {
			ids = append(ids, m.ID)
		}
		if len(main) != 6 || main[0].ID != 1 || main[1].ID != 2 || main[3].ID != 4 || main[4].Role != "tool" || main[4].ID >= 0 ||
			main[4].Content != "Aborted. The tool may have partially executed." || main[5].ID != 5 || main[5].ParentID != main[4].ID ||
			!main[1].Created.Equal(oldT0.Add(2*time.Minute)) || main[1].Extra["_message_uid"] != "msg_a" {
			t.Fatalf("main history %v: %+v", ids, main)
		}
		if b := main[1].Branch; b == nil || b.Total != 2 || b.Options[1].SessionID != "session_alt" {
			t.Fatalf("the regenerated reply is no sibling: %+v", main[1].Branch)
		}
		var withStart struct {
			ContextStart *struct {
				MessageID int64 `json:"message_id"`
			} `json:"context_start"`
		}
		p.call(http.MethodGet, sessions+"session_main", nil, http.StatusOK, &withStart)
		if withStart.ContextStart == nil || withStart.ContextStart.MessageID != 3 {
			t.Fatalf("the compaction's start %+v, want message 3", withStart.ContextStart)
		}
		alt := p.history("session_alt").Messages
		if len(alt) != 2 || alt[1].ID != 9 || alt[1].ParentID != 1 || !alt[1].Created.Equal(oldT0.Add(9*time.Minute)) {
			t.Fatalf("alt history %+v", alt)
		}
		var a oldActivities
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
		e, ok := a.entry("tree_old", "session_main")
		if !ok || !e.Pinned || e.Title != "Imported" || !e.HasUnread || e.LatestRun == nil || e.LatestRun.Status != "failed" ||
			len(e.UnreadRuns) != 1 || e.PathEnd != 5 || !strings.HasPrefix(e.UpdatedAt, "2025-05-06T07:13:09") {
			t.Fatalf("main entry %+v", e)
		}
		if _, listed := a.entry("tree_old", "session_empty"); listed {
			t.Fatalf("an empty branch is listed: %+v", a.Activities["tree_old"])
		}
		cont := p.chat("run-after", "session_alt", "more")
		cont["threadId"] = "tree_old"
		p.send(cont)
		after := p.history("session_alt").Messages
		if len(after) != 4 || after[2].ID <= 40 || after[2].ParentID != 9 || after[3].Content != "after import" {
			t.Fatalf("history after a send %+v", after)
		}
		if roles := lastCall(t, up).roles(); strings.Join(roles, " ") != "user user assistant user" {
			t.Fatalf("upstream messages %v", roles)
		}
	})
}

// The import writes under the old key in hex, so a deployment channel
// sends HMAC-SHA256(old key, Owner) as the old system sent HMAC(old key,
// sub); a deployment configured with another root key is refused unless
// the operator accepts new hashes, and a single-process form without one
// stores the old key in hex.
func TestImportRootKey(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		other := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "another-root-key")
		if _, err := importOld(t, db, other, Options{}, oldDB{tree: legacyapp.Tree{ID: "tree_x"}}); !errors.Is(err, ErrRootKeyDiffers) {
			t.Fatalf("another root key: %v", err)
		}
		none := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
		ks := &keyStore{}
		if _, err := New(catalog(nil), nil, ks, Options{}).importRoot(none, LegacyInput{OldKey: oldKey32}); err != nil ||
			ks.k == nil || ks.k.Reveal() != legacydomain.RootKey(oldKey32) {
			t.Fatalf("the stored root key: %v, %v", ks.k, err)
		}
		if k, err := New(catalog(nil), nil, &keyStore{}, Options{}).importRoot(other, LegacyInput{OldKey: oldKey32, NewRootKey: true}); err != nil ||
			k.Reveal() != "another-root-key" {
			t.Fatalf("accepted new root key: %v, %v", k.Reveal(), err)
		}

		up := fakeoai.New(t, fakeoai.Text("ok"))
		dep := upDeploy(up)
		dep.Channels[0].UserIDField = "user"
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		rep, err := importOld(t, db, plan, Options{Deploy: dep}, legacyTree())
		if err != nil {
			t.Fatal(err)
		}
		owner := string(rep.Accounts[0].Owner)
		p := newCompatProcPlan(t, db, Options{Deploy: dep}, plan)
		p.start()
		cont := p.chat("run-hash", "session_alt", "more")
		cont["threadId"], cont["forwardedProps"] = "tree_old", map[string]any{"model": "up-model", "mode": "chat"}
		p.send(cont)
		var body struct {
			User string `json:"user"`
		}
		rs := up.Requests()
		if err := json.Unmarshal(rs[len(rs)-1].Body, &body); err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, oldKey32)
		mac.Write([]byte(owner))
		if want := hex.EncodeToString(mac.Sum(nil))[:32]; owner == "" || body.User != want {
			t.Fatalf("upstream user %q, want HMAC(old key, %q) %q", body.User, owner, want)
		}
	})
}

// A restored tree containing a user message with inbox_7 advances the inbox
// sequence past 7 on both SQLite and PostgreSQL, so the next queued inbox item
// allocates seq >= 8 and never collides with the restored delivery ID.
func TestImportReservesInboxSeq(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		src := oldDB{
			tree: legacyapp.Tree{ID: "tree_inbox", Title: "Inbox", CreatedAt: oldT0, Sessions: []legacyapp.Session{
				{ID: "session_main", CreatedAt: oldT0},
			}},
			messages: []legacyapp.Message{
				oldMsg(1, "session_main", 0, "user", `{"role":"user","content":"queued","extra":{"_message_uid":"inbox_7"}}`),
				oldMsg(2, "session_main", 1, "assistant", `{"role":"assistant","content":"ok"}`),
			},
		}
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		rep, err := importOld(t, db, plan, Options{}, src)
		if err != nil {
			t.Fatal(err)
		}
		var next inboxdomain.Item
		inboxTx(t, db, inboxdata.New(db), func(ctx context.Context, rp inboxapp.Repos) error {
			var err error
			next, _, err = inboxapp.EnqueueIn(ctx, rp, oldT0, inboxapp.NewItem{
				Owner: rep.Accounts[0].Owner, Branch: "session_main", Kind: inboxdomain.Turn, Mode: inboxdomain.Queued,
				Content: inboxdomain.Content{Text: "fresh"}, Key: "k-after-import",
			})
			return err
		})
		if next.Seq() < 8 {
			t.Fatalf("next inbox item seq = %d after restoring inbox_7, want >= 8", next.Seq())
		}
	})
}
