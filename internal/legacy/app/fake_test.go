package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/legacy/domain"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

var t0 = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

// v0 is an old database in memory, by user and tree.
type v0 struct {
	users       []string
	trees       map[string][]Tree
	messages    map[string][]Message
	compactions map[string]*Compaction
	runs        map[string][]Run
	unread      map[string][]string
	agents      map[string][]Agent
	channels    map[string]Channels
	prefs       map[string]json.RawMessage
	usage       map[string][]UsageEvent
	credits     map[string][]Credit
	memory      map[string]MemoryRows
	receipts    map[string][]Receipt
}

func newV0() *v0 {
	return &v0{trees: map[string][]Tree{}, messages: map[string][]Message{}, compactions: map[string]*Compaction{},
		runs: map[string][]Run{}, unread: map[string][]string{}, agents: map[string][]Agent{}, channels: map[string]Channels{},
		prefs: map[string]json.RawMessage{}, usage: map[string][]UsageEvent{}, credits: map[string][]Credit{},
		memory: map[string]MemoryRows{}, receipts: map[string][]Receipt{}}
}

func (v *v0) Users(context.Context) ([]string, error) { return v.users, nil }
func (v *v0) MaxMessageID(context.Context) (int64, error) {
	var n int64
	for _, ms := range v.messages {
		for _, m := range ms {
			n = max(n, m.ID)
		}
	}
	return n, nil
}
func (v *v0) Trees(_ context.Context, u string) ([]Tree, error)       { return v.trees[u], nil }
func (v *v0) Messages(_ context.Context, t string) ([]Message, error) { return v.messages[t], nil }
func (v *v0) Compaction(_ context.Context, s string) (*Compaction, error) {
	return v.compactions[s], nil
}
func (v *v0) Runs(_ context.Context, _, t string) ([]Run, []string, error) {
	return v.runs[t], v.unread[t], nil
}
func (v *v0) Agents(_ context.Context, u string) ([]Agent, error)    { return v.agents[u], nil }
func (v *v0) Channels(_ context.Context, u string) (Channels, error) { return v.channels[u], nil }
func (v *v0) Preferences(_ context.Context, u string) (json.RawMessage, error) {
	return v.prefs[u], nil
}
func (v *v0) Usage(_ context.Context, u string) ([]UsageEvent, error) { return v.usage[u], nil }
func (v *v0) Credits(_ context.Context, u string) ([]Credit, error)   { return v.credits[u], nil }
func (v *v0) Memory(_ context.Context, u string) (MemoryRows, error) {
	m, ok := v.memory[u]
	if !ok {
		m.Watermarks = map[string]int64{}
	}
	return m, nil
}
func (v *v0) Receipts(_ context.Context, u string) ([]Receipt, error) { return v.receipts[u], nil }

// blobs is the old blob store in memory.
type blobs map[string][]byte

func (b blobs) Get(_ context.Context, k string) ([]byte, error) {
	d, ok := b[k]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return d, nil
}

func (b blobs) List(_ context.Context, prefix string) ([]string, error) {
	var out []string
	for k := range b {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out, nil
}

// sink records every write the import makes.
type sink struct {
	mu              sync.Mutex
	accounts        []string // issuer|subject|owner|name
	minted          int
	reserved        int64
	inboxReserved   inboxdomain.Seq
	inboxBeforeTree map[kernel.TreeID]inboxdomain.Seq
	trees           []convapp.RestoreTree
	failTree        map[kernel.TreeID]error
	receipts        []convdomain.ImportReceipt
	records         []usagedomain.Snapshot
	balances        []usageapp.RestoredBalance
	memory          []memoryapp.RestoredState
	presetErr       map[agentdomain.PresetID]error
	images          [][]byte
	ownerSpace      map[kernel.OwnerID]map[string]string // owner → path → content
	folderErr       error
	catalog         []modelapp.ModelEntry
	channels        []modelapp.ChannelView
	held            int64 // trees and receipts the target already holds besides the ones written
	heldErr         error
	// What each owner's rows got; usageErr fails an owner's usage write.
	runsBy    map[kernel.OwnerID][]actapp.RestoredRun
	unreadBy  map[kernel.OwnerID][]kernel.BranchID
	presetsBy map[kernel.OwnerID]map[agentdomain.PresetID]agentdomain.Spec
	foldersBy map[kernel.OwnerID][]string
	usageErr  map[kernel.OwnerID]error
	requests  []request
	reply     func(r request) (int, any)
}

type request struct {
	method, path string
	owner        kernel.OwnerID
	body         map[string]any
}

func newSink() *sink {
	return &sink{inboxBeforeTree: map[kernel.TreeID]inboxdomain.Seq{}, failTree: map[kernel.TreeID]error{},
		ownerSpace: map[kernel.OwnerID]map[string]string{}, presetErr: map[agentdomain.PresetID]error{},
		runsBy: map[kernel.OwnerID][]actapp.RestoredRun{}, unreadBy: map[kernel.OwnerID][]kernel.BranchID{},
		presetsBy: map[kernel.OwnerID]map[agentdomain.PresetID]agentdomain.Spec{}, foldersBy: map[kernel.OwnerID][]string{},
		usageErr: map[kernel.OwnerID]error{}}
}

type accounts struct{ *sink }

func (s accounts) Do(_ context.Context, issuer, subject string, owner kernel.OwnerID, name string) (kernel.OwnerID, error) {
	if owner == "" {
		s.minted++
		owner = kernel.OwnerID(fmt.Sprintf("minted%d", s.minted))
	}
	s.accounts = append(s.accounts, strings.Join([]string{issuer, subject, string(owner), name}, "|"))
	return owner, nil
}

type convs struct{ *sink }

func (s convs) Reserve(_ context.Context, no int64) error { s.reserved = no; return nil }
func (s convs) Do(_ context.Context, t convapp.RestoreTree) error {
	s.inboxBeforeTree[t.ID] = s.inboxReserved
	if err := s.failTree[t.ID]; err != nil {
		return err
	}
	s.trees = append(s.trees, t)
	return nil
}
func (s convs) Receipt(_ context.Context, rc convdomain.ImportReceipt) error {
	s.receipts = append(s.receipts, rc)
	return nil
}
func (s convs) Held(context.Context) (int64, error) {
	return s.held + int64(len(s.trees)+len(s.receipts)), s.heldErr
}

type inboxes struct{ *sink }

func (s inboxes) Do(_ context.Context, seq inboxdomain.Seq) error {
	s.inboxReserved = max(s.inboxReserved, seq)
	return nil
}

type usages struct{ *sink }

func (s usages) Do(_ context.Context, rs []usagedomain.Snapshot, bs []usageapp.RestoredBalance) error {
	var owner kernel.OwnerID
	if len(rs) > 0 {
		owner = rs[0].Attribution.Owner
	} else {
		owner = bs[0].Owner
	}
	if err := s.usageErr[owner]; err != nil {
		return err
	}
	s.records, s.balances = append(s.records, rs...), append(s.balances, bs...)
	return nil
}

type memories struct{ *sink }

func (s memories) Do(_ context.Context, st memoryapp.RestoredState) error {
	s.memory = append(s.memory, st)
	return nil
}

type runs struct{ *sink }

func (s runs) Do(_ context.Context, owner kernel.OwnerID, rs []actapp.RestoredRun, unread []kernel.BranchID) error {
	s.runsBy[owner], s.unreadBy[owner] = append(s.runsBy[owner], rs...), append(s.unreadBy[owner], unread...)
	return nil
}

type presets struct{ *sink }

func (s presets) Do(_ context.Context, p kernel.Principal, id agentdomain.PresetID, sp agentdomain.Spec) (agentdomain.PresetView, error) {
	if err := s.presetErr[id]; err != nil {
		return agentdomain.PresetView{}, err
	}
	if s.presetsBy[p.Owner] == nil {
		s.presetsBy[p.Owner] = map[agentdomain.PresetID]agentdomain.Spec{}
	}
	s.presetsBy[p.Owner][id] = sp
	return agentdomain.PresetView{}, nil
}

type catalog struct{ *sink }

func (s catalog) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	return s.catalog, nil
}

type channelList struct{ *sink }

func (s channelList) List(context.Context, modeldomain.Scope) ([]modelapp.ChannelView, error) {
	return s.channels, nil
}

type images struct{ *sink }

func (s images) PutImage(_ context.Context, _ kernel.OwnerID, _ string, r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	s.images = append(s.images, b)
	return fmt.Sprintf("img%d", len(s.images)), err
}

type space struct{ *sink }

func (s space) Put(_ context.Context, owner kernel.OwnerID, p filesdomain.Path, data []byte, _ string, _ ...func(context.Context, store.Tx) error) (filesdomain.EntryView, error) {
	if len(data) > 64 {
		return filesdomain.EntryView{}, filesdomain.ErrTooLarge
	}
	if s.ownerSpace[owner] == nil {
		s.ownerSpace[owner] = map[string]string{}
	}
	s.ownerSpace[owner][p.String()] = string(data)
	return filesdomain.EntryView{Path: p}, nil
}

func (s space) MakeFolder(_ context.Context, owner kernel.OwnerID, p filesdomain.Path) error {
	if s.folderErr != nil {
		return s.folderErr
	}
	s.foldersBy[owner] = append(s.foldersBy[owner], p.String())
	return nil
}

// ServeHTTP records the old frontend's request and answers as reply says;
// by default a list is empty and a write succeeds.
func (s *sink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p, _ := identity.PrincipalFrom(r.Context())
	var body map[string]any
	raw, _ := io.ReadAll(r.Body)
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	rq := request{method: r.Method, path: r.URL.Path, owner: p.Owner, body: body}
	s.mu.Lock()
	s.requests = append(s.requests, rq)
	s.mu.Unlock()
	code, out := http.StatusOK, any([]any{})
	switch {
	case s.reply != nil:
		code, out = s.reply(rq)
	case r.Method == http.MethodPost && (r.URL.Path == "/v1/providers" || r.URL.Path == "/v1/models" ||
		strings.HasSuffix(r.URL.Path, "/bindings")):
		code, out = http.StatusCreated, map[string]any{}
	case r.Method != http.MethodGet:
		out = map[string]any{}
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(out)
}

// importer runs the import of v with the sink's fakes under id.
func importer(v *v0, b blobs, s *sink, id ldomain.Identity, key []byte) *Import {
	return NewImport(Deps{Source: v, Blobs: b, OldKey: key, Identity: id, Accounts: accounts{s}, Conv: convs{s},
		Inbox: inboxes{s}, Usage: usages{s}, Memory: memories{s}, Runs: runs{s}, Presets: presets{s}, Catalog: catalog{s},
		Channels: channelList{s}, Images: images{s}, Space: space{s}, API: s, Registry: wire.NewRegistry()})
}

var oidcID = ldomain.Identity{Issuer: "https://idp.example", SingleIssuer: "single", SingleSubject: "owner"}

func data(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func i64(n int64) *int64 { return &n }
