package app

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/legacy/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

var oldKey = bytes.Repeat([]byte{7}, 32)

func sealed(t *testing.T, plain string) []byte {
	t.Helper()
	block, _ := aes.NewCipher(oldKey)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	return gcm.Seal(nonce, nonce, []byte(plain), nil)
}

func oneTree(v *v0, user, tree, session string, first int64) {
	v.trees[user] = append(v.trees[user], Tree{ID: tree, CreatedAt: at(0), SessionPins: true, Sessions: []Session{{ID: session,
		CreatedAt: at(0), HasMemory: true, MemorySource: "src-" + session, MemoryMode: "enabled"}}})
	v.messages[tree] = []Message{msgRow(first, session, 0, "user", text("user", "hi")),
		msgRow(first+1, session, first, "assistant", text("assistant", "hello"))}
}

// Every old user is imported under the account the new deployment will
// resolve: under OIDC a well-formed sub is the Owner, another sub gets a
// fresh one, and the auth-off user has none and is reported skipped. The
// message number allocator is moved past every old message first; each
// account takes the user's last recorded display name.
func TestImportAccounts(t *testing.T) {
	v := newV0()
	v.users = []string{"", alice, "auth0|bob"}
	oneTree(v, alice, "tree_a", "session_a", 1)
	oneTree(v, "auth0|bob", "tree_b", "session_b", 10)
	v.usage[alice] = []UsageEvent{{ID: 1, UserName: "Al", Model: "m", Success: true}, {ID: 2, Model: "m", Success: true}}
	s := newSink()
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://idp.example|" + alice + "|" + alice + "|Al", "https://idp.example|auth0|bob|minted1|"}
	if !slices.Equal(s.accounts, want) || s.reserved != 11 {
		t.Fatalf("accounts %q, reserved %d", s.accounts, s.reserved)
	}
	if !slices.Equal(rep.SkippedUsers, []string{""}) || len(rep.Accounts) != 2 || !rep.Accounts[0].HashKept || rep.Accounts[1].HashKept {
		t.Fatalf("report %+v", rep)
	}
	if len(s.trees) != 2 || s.trees[1].Owner != "minted1" || rep.Trees != 2 || rep.Messages != 4 {
		t.Fatalf("trees %+v", s.trees)
	}
	if len(s.memory) != 2 || s.memory[0].Threads[0].Source != "src-session_a" || s.memory[0].Owner != alice {
		t.Fatalf("memory %+v", s.memory)
	}
	single := ldomain.Identity{SingleIssuer: "single", SingleSubject: "owner"}
	s = newSink()
	rep, _ = importer(v, nil, s, single, oldKey).Do(context.Background())
	if len(s.accounts) != 1 || s.accounts[0] != "single|owner|minted1|" || len(rep.SkippedUsers) != 2 {
		t.Fatalf("single form: accounts %q, skipped %q", s.accounts, rep.SkippedUsers)
	}
}

// The target must be empty. Replaying the first user's channels, agents and
// preferences comes before the trees that would meet the stored ones, so a
// second run on the same store would duplicate them before it failed: it is
// refused before the first write, whatever the old database holds, and a
// target that cannot be asked fails the import just the same.
func TestImportIntoNonEmptyTargetWritesNothing(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	oneTree(v, alice, "tree_a", "session_a", 1)
	v.channels[alice] = Channels{Providers: []Provider{{ID: "mine", Name: "Mine", ExecutionMode: "server", BaseURL: "https://up.example/v1",
		Enabled: true, Formats: []string{"openai"}, Endpoints: data(map[string]any{}), SealedKey: sealed(t, "sk-mine")}}}
	v.agents[alice] = []Agent{{ID: "agent1", Name: "A", Model: "m"}}
	v.prefs[alice] = data(map[string]any{"theme": "dark"})
	v.usage[alice] = []UsageEvent{{ID: 1, Model: "m", Success: true}}
	for name, tc := range map[string]struct {
		held int64
		err  error
		want error
	}{
		"target not empty": {held: 1, want: ErrTargetNotEmpty},
		"cannot be asked":  {err: errors.New("store down"), want: nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSink()
			s.held, s.heldErr = tc.held, tc.err
			rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || (tc.err != nil && !errors.Is(err, tc.err)) {
				t.Fatalf("Do = %v, want %v", err, cmp.Or(tc.want, tc.err))
			}
			if s.reserved != 0 || s.inboxReserved != 0 || len(s.accounts) != 0 || len(s.requests) != 0 || len(s.trees) != 0 || len(s.records) != 0 ||
				len(s.presetsBy) != 0 || len(s.memory) != 0 || len(s.runsBy) != 0 || len(s.receipts) != 0 || rep.Trees != 0 || len(rep.Accounts) != 0 {
				t.Fatalf("a refused import wrote: reserved %d, inbox %d, accounts %q, %d requests, %d trees, %d usage records, %d presets, report %+v",
					s.reserved, s.inboxReserved, s.accounts, len(s.requests), len(s.trees), len(s.records), len(s.presetsBy), rep)
			}
		})
	}
	fresh := newV0()
	fresh.users = []string{alice}
	oneTree(fresh, alice, "tree_a", "session_a", 1)
	s := newSink()
	if _, err := importer(fresh, nil, s, oidcID, oldKey).Do(context.Background()); err != nil || len(s.trees) != 1 {
		t.Fatalf("into an empty target: %v, %d trees", err, len(s.trees))
	}
}

// A tree the new history cannot hold fails alone: it is reported and the
// other trees, and the user's other rows, are imported.
func TestImportTreeFailsAlone(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	oneTree(v, alice, "tree_a", "session_a", 1)
	oneTree(v, alice, "tree_b", "session_b", 10)
	v.usage[alice] = []UsageEvent{{ID: 1, Model: "m", Success: true}}
	s := newSink()
	s.failTree["tree_a"] = convapp.ErrRestoreExists
	if _, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background()); !errors.Is(err, convapp.ErrRestoreExists) {
		t.Fatalf("a storage failure stops the import: %v", err)
	}
	s = newSink()
	s.failTree["tree_a"] = ErrTreeShape
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.FailedTrees != 1 || rep.Trees != 1 || len(rep.Problems) != 1 || rep.Clean() || len(s.records) != 1 ||
		len(s.memory) != 1 || len(s.memory[0].Threads) != 1 {
		t.Fatalf("report %+v, records %d, memory %+v", rep, len(s.records), s.memory)
	}
}

// The model configuration is written through the old frontend's routes as
// the user's rows hold it: providers (the seeded ones first removed) with
// their keys opened under the old key, the catalog, bindings and the order
// with the deployment's channels; a provider the new system refuses, or a
// key that does not open, is a problem of that item alone. A machine
// channel is written with no computer, its pairing not imported, and
// counted unbound.
func TestImportChannels(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	v.channels[alice] = Channels{
		Providers: []Provider{
			{ID: "mine", Name: "Mine", ExecutionMode: "server", BaseURL: "https://up.example/v1", Enabled: true, Formats: []string{"openai"},
				Endpoints: data(map[string]any{}), Position: 1, SealedKey: sealed(t, "sk-mine")},
			{ID: "bad", Name: "Bad", ExecutionMode: "server", BaseURL: "https://b.example", Position: 2, SealedKey: []byte("garbage-garbage")},
			{ID: "lan", Name: "LAN", ExecutionMode: "machine", MachineID: "m-af3d6cdf", BaseURL: "http://192.168.1.20:11434/v1",
				Enabled: true, Position: 3, SealedKey: sealed(t, "sk-lan")},
			{ID: "refused", Name: "Refused", ExecutionMode: "elsewhere", Position: 4}},
		Catalog: data([]any{map[string]any{"id": "m1", "name": "M1"}, map[string]any{"id": "seeded", "name": "Seeded"}}),
		Bindings: []Binding{{Provider: "mine", Model: "m1", Override: "up", Formats: []string{"openai"}},
			{Provider: "lan", Model: "m1", Formats: []string{"openai"}}},
		Positions: []Position{{Provider: "managed:official", Position: 0}},
	}
	s := newSink()
	s.reply = func(r request) (int, any) {
		switch {
		case r.method == http.MethodGet && r.path == "/v1/providers":
			return http.StatusOK, []any{map[string]any{"id": "default"}, map[string]any{"id": "mine"}, map[string]any{"id": "bad"},
				map[string]any{"id": "lan"}}
		case r.method == http.MethodGet && r.path == "/v1/providers/official":
			return http.StatusOK, map[string]any{"channels": []any{map[string]any{"id": "managed:official"}}}
		case r.method == http.MethodGet && r.path == "/v1/models":
			return http.StatusOK, []any{map[string]any{"id": "seeded"}, map[string]any{"id": "other"}}
		case r.method == http.MethodPost && r.path == "/v1/providers" && r.body["execution_mode"] == "elsewhere":
			return http.StatusBadRequest, map[string]any{"error": "execution_mode must be server, client or machine"}
		case r.method == http.MethodPost && !strings.HasSuffix(r.path, "/reorder"):
			return http.StatusCreated, map[string]any{}
		}
		return http.StatusOK, map[string]any{}
	}
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, r := range s.requests {
		if r.owner != alice {
			t.Fatalf("request as %q", r.owner)
		}
		calls = append(calls, r.method+" "+r.path)
	}
	want := []string{"GET /v1/providers", "DELETE /v1/providers/default", "DELETE /v1/providers/mine", "DELETE /v1/providers/bad",
		"DELETE /v1/providers/lan", "POST /v1/providers", "POST /v1/providers", "POST /v1/providers", "POST /v1/providers",
		"GET /v1/models", "DELETE /v1/models/other", "POST /v1/models", "PUT /v1/models/seeded", "POST /v1/models/reorder",
		"POST /v1/providers/mine/bindings", "POST /v1/providers/lan/bindings",
		"GET /v1/providers", "GET /v1/providers/official", "POST /v1/providers/reorder"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if s.requests[5].body["api_key"] != "sk-mine" || s.requests[6].body["api_key"] != nil {
		t.Fatalf("keys %v %v", s.requests[5].body["api_key"], s.requests[6].body["api_key"])
	}
	lan := s.requests[7].body
	if _, named := lan["machine_id"]; named || lan["execution_mode"] != "machine" || lan["api_key"] != "sk-lan" ||
		lan["base_url"] != "http://192.168.1.20:11434/v1" {
		t.Fatalf("machine channel %v", lan)
	}
	if ids := s.requests[len(s.requests)-1].body["ids"].([]any); !slices.Equal(ids, []any{"managed:official", "mine", "bad", "lan"}) {
		t.Fatalf("order %v", ids)
	}
	if rep.Keys != 2 || rep.Providers != 3 || rep.Unbound != 1 || rep.Models != 2 || len(rep.Problems) != 2 {
		t.Fatalf("report %+v", rep)
	}
	s = newSink()
	v.channels[alice] = Channels{}
	if _, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background()); err != nil || len(s.requests) != 0 {
		t.Fatalf("a user served the defaults writes no configuration: %v, %v", s.requests, err)
	}
}

// Agents keep their ids, as messages and the frontend name them: the old
// thinking switch is a level, the model is the catalog's id of the key
// the agent named, repeated tools are kept once; a preset the new system
// refuses is a problem of that agent.
func TestImportAgents(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	on, bad := "true", "Not A Level!"
	v.agents[alice] = []Agent{
		{ID: "agent_a", Name: "A", SystemPrompt: "p", Model: "m1", Thinking: &on, Tools: []string{"runner", "runner", "web"}},
		{ID: "agent_b", Name: "B", Thinking: &bad},
		{ID: "agent_c", Name: "C", Skills: []string{"gone"}},
	}
	s := newSink()
	s.catalog = []modelapp.ModelEntry{{ID: "id-m1", Key: "m1"}}
	s.presetErr["agent_c"] = agentdomain.ErrUnknownSkill
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a := s.presetsBy[alice]["agent_a"]
	if a.Model != "id-m1" || a.Thinking != kernel.ThinkingHigh || a.Mode != agentdomain.ModeAgent || !slices.Equal(a.ToolGroups, []string{"runner", "web"}) ||
		a.Instructions != "p" {
		t.Fatalf("agent a %+v", a)
	}
	if b := s.presetsBy[alice]["agent_b"]; b.Thinking != "" || b.Model != "" {
		t.Fatalf("agent b %+v", b)
	}
	if rep.Agents != 2 || len(rep.Problems) != 2 {
		t.Fatalf("report %+v", rep)
	}
}

// Usage events are finished request records at their time, on the
// channel their provider is now (a deployment channel keeps its id) and
// the model whose key they named; balances are the old ones.
func TestImportUsage(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	v.usage[alice] = []UsageEvent{
		{ID: 1, Model: "m1", Provider: "mine", Prompt: 10, Completion: 3, Cached: 4, CacheWrite: 1, Success: true, CreatedAt: at(1)},
		{ID: 2, Model: "gone-model", Provider: "managed:official", Success: false, Agent: "memory_stage1", CreatedAt: at(2)},
		{ID: 3, Model: "m1", Success: true},
	}
	v.credits[alice] = []Credit{{Provider: "managed:official", Balance: 123}}
	s := newSink()
	s.catalog = []modelapp.ModelEntry{{ID: "id-m1", Key: "m1"}}
	s.channels = []modelapp.ChannelView{{ID: "ch_1", Key: "mine"}}
	if _, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := s.records
	if len(r) != 3 {
		t.Fatalf("%d records", len(r))
	}
	if a := r[0].Attribution; r[0].ID != "v0-usage-1" || a.ChannelID != "ch_1" || a.CatalogModelID != "id-m1" || a.UpstreamModel != "m1" ||
		a.Purpose != "run" || a.Owner != alice || r[0].Status != usagedomain.StatusCompleted || !r[0].StartedAt.Equal(at(1)) ||
		r[0].Usage != (usagedomain.TokenUsage{Known: true, Input: 10, CachedInput: 4, CacheWrite: 1, Output: 3}) {
		t.Fatalf("record 1 %+v", r[0])
	}
	if a := r[1].Attribution; a.ChannelID != "managed:official" || a.CatalogModelID != "gone-model" || a.Purpose != "memory_stage1" ||
		r[1].Status != usagedomain.StatusFailed || r[1].Usage.Known {
		t.Fatalf("record 2 %+v", r[1])
	}
	if r[2].Attribution.ChannelID != "unknown" {
		t.Fatalf("record 3 %+v", r[2])
	}
	for _, rec := range r {
		if _, err := usagedomain.Restore(rec); err != nil {
			t.Fatalf("record %s does not restore: %v", rec.ID, err)
		}
	}
	if len(s.balances) != 1 || s.balances[0].Micro != 123 || s.balances[0].Channel != "managed:official" {
		t.Fatalf("balances %+v", s.balances)
	}
}

// An old row's output is what its total holds beyond the prompt, so
// old and new rows in one summary mean the same: Gemini rows before 10-13 and Grok rows left reasoning out of
// completion_tokens and in total_tokens, as these rows from production
// did; other rows' total is prompt plus completion, or none was stored.
func TestImportUsageOutputIsBillable(t *testing.T) {
	for _, c := range []struct {
		name                      string
		prompt, completion, total int64
		want                      int64
	}{
		{"total is prompt plus completion", 4213, 64, 4277, 64},
		{"gemini thoughts in the total only", 7050, 676, 8125, 1075},
		{"grok reasoning in the total only", 53487, 1659, 55255, 1768},
		{"no total stored", 10, 3, 0, 3},
	} {
		e := UsageEvent{ID: 1, Model: "m", Prompt: c.prompt, Completion: c.completion, Total: c.total, Success: true}
		u := recordOf(alice, e, nil, nil).Usage
		if u.Output != c.want || u.Input != c.prompt || u.Reasoning != 0 {
			t.Errorf("%s: usage %+v, want output %d", c.name, u, c.want)
		}
	}
}

// Memory: the pipeline rows, the sessions' memory rows with their source
// ids, a fixed context and the memory root of the user's cloud space, its
// git bookkeeping left out.
func TestImportMemory(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	oneTree(v, alice, "tree_a", "session_a", 1)
	ctxRaw := data([]string{"likes tea"})
	v.trees[alice][0].Sessions[0].MemoryContext = &ctxRaw
	v.trees[alice][0].Sessions[0].MemoryMode = "polluted"
	v.memory[alice] = MemoryRows{Outputs: []Stage1Output{{ThreadID: "src-session_a", SourceUpdatedAt: 5, Summary: "tea", UsageCount: i64(2)}},
		Watermarks: map[string]int64{"src-session_a": 5}, MaxThreadCount: 1, NotBefore: 9}
	b := blobs{"u/" + alice + "/.agents/memories/memory_summary.md": []byte("v1"), "u/" + alice + "/.agents/memories/.git/HEAD": []byte("x"),
		"u/" + alice + "/other.txt": []byte("not memory")}
	s := newSink()
	rep, err := importer(v, b, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := s.memory[0]
	if th := m.Threads[0]; th.Mode != "polluted" || !slices.Equal(th.Context, []string{"likes tea"}) || th.Delegate || th.Branch != "session_a" {
		t.Fatalf("thread %+v", th)
	}
	if len(m.Outputs) != 1 || *m.Outputs[0].UsageCount != 2 || m.Watermarks["src-session_a"] != 5 || m.NotBefore != 9 {
		t.Fatalf("state %+v", m)
	}
	if len(m.Files) != 1 || string(m.Files["memory_summary.md"]) != "v1" || rep.MemoryFiles != 1 || rep.MemoryOutputs != 1 {
		t.Fatalf("files %v", m.Files)
	}
}

// The old cloud space outside the memory root becomes the owner's: every
// object a file at its path, every folder marker (the object store's '/'
// or the file store's escape of it) a folder; a file the new space
// refuses fails alone. With auth off the old root u/ also holds the other
// users' spaces, which are theirs.
func TestImportCloudSpace(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	b := blobs{"u/" + alice + "/docs/a.md": []byte("a"), "u/" + alice + "/docs/": nil, "u/" + alice + "/empty__0x2f__": nil,
		"u/" + alice + "/images/uploaded/x.png": []byte("png"), "u/" + alice + "/big.bin": bytes.Repeat([]byte("x"), 65),
		"u/" + alice + "/.agents/memories/memory_summary.md": []byte("m")}
	s := newSink()
	rep, err := importer(v, b, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sp := s.ownerSpace[alice]; len(sp) != 2 || sp["docs/a.md"] != "a" || sp["images/uploaded/x.png"] != "png" {
		t.Fatalf("space %v", s.ownerSpace)
	}
	if !slices.Equal(s.foldersBy[alice], []string{"docs", "empty"}) || rep.CloudFiles != 2 || rep.CloudFolders != 2 {
		t.Fatalf("folders %v, report %+v", s.foldersBy[alice], rep)
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Item, "big.bin") {
		t.Fatalf("problems %+v", rep.Problems)
	}

	v = newV0()
	v.users = []string{"", alice}
	b = blobs{"u/shared.txt": []byte("mine"), "u/" + alice + "/hers.txt": []byte("hers")}
	s = newSink()
	if _, err := importer(v, b, s, ldomain.Identity{SingleIssuer: "single", SingleSubject: "owner"}, oldKey).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sp := s.ownerSpace["minted1"]; len(s.ownerSpace) != 1 || len(sp) != 1 || sp["shared.txt"] != "mine" {
		t.Fatalf("auth-off space %v", s.ownerSpace)
	}
}

// Ended runs go to the list with their outcome, last message, stop and
// the user's acks; a run left running ended interrupted; an old run id
// that is not a well-formed id is hashed, the old one kept as the
// client's. Receipts keep their keys, under a hash no new request has.
// Preferences are written as the switches that were on.
func TestImportRunsReceiptsPreferences(t *testing.T) {
	v := newV0()
	v.users = []string{alice}
	oneTree(v, alice, "tree_a", "session_a", 1)
	stop := data(map[string]any{"kind": "exhausted", "channel": "c", "error": "e"})
	v.runs["tree_a"] = []Run{{ID: "run-1", Session: "session_a", Status: "succeeded", Final: 2, Read: true},
		{ID: "run 2/odd", Session: "session_a", Status: "failed", Stop: &stop, Final: 2},
		{ID: "run-3", Session: "session_a", Status: "running", Read: true}}
	v.unread["tree_a"] = []string{"session_a"}
	v.receipts[alice] = []Receipt{{Source: "cli", Key: "k1", Hash: "abc", Tree: "tree_a", Session: "session_a", MessageIDs: []int64{1, 2}}}
	v.prefs[alice] = data(map[string]bool{"memory_enabled": true, "experience_improvement_enabled": false})
	s := newSink()
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := s.runsBy[alice]
	if len(r) != 3 || r[0].Outcome != actdomain.OutcomeCompleted || !r[0].Read || r[0].FinalNo != 2 || r[0].Run != "run-1" {
		t.Fatalf("runs %+v", r)
	}
	if r[1].Outcome != actdomain.OutcomeFailed || r[1].Stop == nil || r[1].Stop.Kind != "exhausted" || r[1].ClientRun != "run 2/odd" ||
		!strings.HasPrefix(string(r[1].Run), "v0-") || r[1].Read {
		t.Fatalf("run 2 %+v", r[1])
	}
	if r[2].Outcome != actdomain.OutcomeInterrupted || r[2].Read {
		t.Fatalf("run 3 %+v", r[2])
	}
	if !slices.Equal(s.unreadBy[alice], []kernel.BranchID{"session_a"}) || rep.Runs != 3 {
		t.Fatalf("unread %v", s.unreadBy[alice])
	}
	rc := s.receipts[0]
	if rc.Key.Key() != "k1" || rc.Key.ContentHash() != "v0:abc" || rc.Tree != "tree_a" || !slices.Equal(rc.Nos, []int64{1, 2}) {
		t.Fatalf("receipt %+v", rc)
	}
	var put map[string]any
	for _, q := range s.requests {
		if q.method == http.MethodPut && q.path == "/v1/preferences" {
			put = q.body
		}
	}
	if put["memory_enabled"] != true || len(put) != 1 {
		t.Fatalf("preferences %v", put)
	}
}

// A user who only uploaded cloud files has no SQL rows in the old database;
// their u/<sub>/ prefix still creates their account and imports their files,
// merged with SQL users without duplicating anyone or mistaking auth-off
// paths for OIDC subjects.
func TestImportCloudOnlyUsers(t *testing.T) {
	v := newV0()
	b := blobs{
		"u/123456/docs/a.md":                   []byte("only-file"),
		"u/123456/docs/":                       nil,
		"u/auth0|bob/notes.txt":                []byte("bob-note"),
		"u/shared.txt":                         []byte("auth-off"),
		"u/rootdir/":                           nil,
		"u/.agents/memories/memory_summary.md": []byte("m"),
	}
	s := newSink()
	rep, err := importer(v, b, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantAcc := []string{
		"https://idp.example|123456|123456|",
		"https://idp.example|auth0|bob|minted1|",
	}
	if !slices.Equal(s.accounts, wantAcc) || !slices.Equal(rep.SkippedUsers, []string{""}) {
		t.Fatalf("accounts %q, skipped %q", s.accounts, rep.SkippedUsers)
	}
	if rep.CloudFiles != 2 || rep.CloudFolders != 1 || !rep.Clean() {
		t.Fatalf("report %+v", rep)
	}
	if s.ownerSpace["123456"]["docs/a.md"] != "only-file" || s.ownerSpace["minted1"]["notes.txt"] != "bob-note" {
		t.Fatalf("ownerSpace %v", s.ownerSpace)
	}

	// Merging SQL users and blob users deduplicates and sorts them.
	v = newV0()
	v.users = []string{"", alice}
	oneTree(v, alice, "tree_a", "session_a", 1)
	b = blobs{"u/" + alice + "/a.txt": []byte("alice"), "u/123456/b.txt": []byte("cloud")}
	s = newSink()
	rep, err = importer(v, b, s, oidcID, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantMerged := []string{
		"https://idp.example|123456|123456|",
		"https://idp.example|" + alice + "|" + alice + "|",
	}
	if !slices.Equal(s.accounts, wantMerged) || !slices.Equal(rep.SkippedUsers, []string{""}) || rep.CloudFiles != 2 || rep.Trees != 1 {
		t.Fatalf("merged accounts %q, skipped %q, report %+v", s.accounts, rep.SkippedUsers, rep)
	}

	// Single-user form with only cloud files imports subdirectories under u/ as
	// folders of the auth-off user rather than treating them as OIDC users.
	single := ldomain.Identity{SingleIssuer: "single", SingleSubject: "owner"}
	v = newV0()
	b = blobs{"u/docs/a.md": []byte("local-a"), "u/shared.txt": []byte("local-b")}
	s = newSink()
	rep, err = importer(v, b, s, single, oldKey).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.accounts) != 1 || len(rep.SkippedUsers) != 0 || rep.CloudFiles != 2 || s.ownerSpace["minted1"]["docs/a.md"] != "local-a" {
		t.Fatalf("single cloud-only: accounts %q, skipped %q, space %v, report %+v", s.accounts, rep.SkippedUsers, s.ownerSpace, rep)
	}
}

// Client refusals (4xx) on configuration items are recorded in Problems and
// allow the import to proceed, whereas server/storage failures (5xx) abort
// the import immediately instead of leaving a partial configuration.
func TestImportConfigServerErrorStopsImport(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		v := newV0()
		v.users = []string{alice}
		v.channels[alice] = Channels{Providers: []Provider{{ID: "p1", Name: "P1", ExecutionMode: "elsewhere"}}}
		oneTree(v, alice, "tree_a", "session_a", 1)
		s := newSink()
		s.reply = func(r request) (int, any) {
			if r.method == http.MethodPost && r.path == "/v1/providers" {
				return status, map[string]any{"error": "unsupported provider"}
			}
			if r.method == http.MethodGet && r.path == "/v1/providers/official" {
				return http.StatusOK, map[string]any{"channels": []any{}}
			}
			return http.StatusOK, []any{}
		}
		rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
		if err != nil {
			t.Fatalf("status %d aborted import: %v", status, err)
		}
		if len(rep.Problems) != 1 || rep.Trees != 1 || rep.Clean() {
			t.Fatalf("status %d: report %+v", status, rep)
		}
	}

	v := newV0()
	v.users = []string{alice}
	v.channels[alice] = Channels{Providers: []Provider{{ID: "p1", Name: "P1", ExecutionMode: "server"}}}
	oneTree(v, alice, "tree_a", "session_a", 1)
	s := newSink()
	s.reply = func(r request) (int, any) {
		if r.method == http.MethodPost && r.path == "/v1/providers" {
			return http.StatusInternalServerError, map[string]any{"error": "database unavailable"}
		}
		return http.StatusOK, []any{}
	}
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected 500 error, got %v (problems=%+v)", err, rep.Problems)
	}
	if len(rep.Problems) != 0 || len(s.trees) != 0 {
		t.Fatalf("500 was swallowed or continued to trees: problems=%+v trees=%d", rep.Problems, len(s.trees))
	}

	// Folder creation storage errors also abort the import rather than being
	// downgraded to a problem.
	v = newV0()
	v.users = []string{alice}
	s = newSink()
	s.folderErr = errors.New("disk full")
	if _, err := importer(v, blobs{"u/" + alice + "/docs/": nil}, s, oidcID, oldKey).Do(context.Background()); err == nil {
		t.Fatal("folder storage failure returned nil")
	}
}

// Restoring trees reserves inbox_items.seq before each converted tree is
// written, covering all public wire.NodeUID inbox_<seq> values (user turns,
// named assistant replies, imported tool results) while skipping hidden
// injections, non-canonical inbox IDs, and shape-failed trees.
func TestImportReservesInboxSeq(t *testing.T) {
	t.Run("public UIDs reserved before commit, shape-failed trees skipped", func(t *testing.T) {
		v := newV0()
		v.users = []string{alice}
		v.trees[alice] = []Tree{
			{ID: "tree_user", CreatedAt: at(0), Sessions: []Session{{ID: "session_user", CreatedAt: at(0)}}},
			{ID: "tree_asst", CreatedAt: at(5), Sessions: []Session{{ID: "session_asst", CreatedAt: at(5)}}},
			{ID: "tree_bad_shape", CreatedAt: at(10), Sessions: []Session{{ID: "session_bad", CreatedAt: at(10)}}},
		}
		v.messages["tree_user"] = []Message{
			msgRow(1, "session_user", 0, "user", map[string]any{"role": "user", "content": "queued", "extra": map[string]any{"_message_uid": "inbox_7"}}),
			msgRow(2, "session_user", 1, "user", map[string]any{"role": "user", "content": "hidden", "extra": map[string]any{"hidden": true, "_message_uid": "inbox_80"}}),
			msgRow(3, "session_user", 2, "user", map[string]any{"role": "user", "content": "non-canonical", "extra": map[string]any{"_message_uid": "inbox_0077"}}),
			msgRow(4, "session_user", 3, "user", map[string]any{"role": "user", "content": "zero", "extra": map[string]any{"_message_uid": "inbox_0"}}),
		}
		v.messages["tree_asst"] = []Message{
			msgRow(5, "session_asst", 0, "user", text("user", "hi")),
			msgRow(6, "session_asst", 5, "assistant", map[string]any{"role": "assistant", "content": "", "tool_calls": []map[string]any{
				{"id": "c1", "type": "function", "function": map[string]any{"name": "Read", "arguments": "{}"}},
			}, "extra": map[string]any{"_message_uid": "inbox_50"}}),
			msgRow(7, "session_asst", 6, "tool", map[string]any{"role": "tool", "tool_call_id": "c1", "tool_name": "Read", "content": "ok", "extra": map[string]any{"_message_uid": "inbox_30"}}),
		}
		// Broken parent chain fails conversion before reservation.
		v.messages["tree_bad_shape"] = []Message{
			msgRow(8, "session_bad", 0, "user", map[string]any{"role": "user", "content": "a", "extra": map[string]any{"_message_uid": "inbox_999"}}),
			msgRow(9, "session_bad", 999, "user", text("user", "orphan")),
		}
		s := newSink()
		rep, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if rep.Trees != 2 || rep.FailedTrees != 1 || s.inboxReserved != 50 {
			t.Fatalf("report %+v, inboxReserved = %d, want 50", rep, s.inboxReserved)
		}
		if s.inboxBeforeTree["tree_user"] != 7 || s.inboxBeforeTree["tree_asst"] != 50 {
			t.Fatalf("inboxBeforeTree = %+v, want tree_user=7 tree_asst=50", s.inboxBeforeTree)
		}
	})

	t.Run("partial failure after conversion keeps reservation", func(t *testing.T) {
		v := newV0()
		v.users = []string{alice}
		v.trees[alice] = []Tree{
			{ID: "tree_partial", CreatedAt: at(0), Sessions: []Session{{ID: "session_partial", CreatedAt: at(0)}}},
		}
		v.messages["tree_partial"] = []Message{
			msgRow(1, "session_partial", 0, "user", map[string]any{"role": "user", "content": "queued", "extra": map[string]any{"_message_uid": "inbox_12"}}),
		}
		s := newSink()
		s.failTree["tree_partial"] = errors.New("mid-batch write failed")
		if _, err := importer(v, nil, s, oidcID, oldKey).Do(context.Background()); err == nil {
			t.Fatal("expected write failure")
		}
		if s.inboxBeforeTree["tree_partial"] != 12 || s.inboxReserved != 12 {
			t.Fatalf("before=%d reserved=%d, want 12 reserved before Conv.Do", s.inboxBeforeTree["tree_partial"], s.inboxReserved)
		}
	})
}
