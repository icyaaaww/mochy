package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

const owner kernel.OwnerID = "u1"

// world is the state the fakes read and record.
type world struct {
	t        *testing.T
	branches *actapp.BranchAccess
	owners   map[kernel.BranchID]kernel.OwnerID
	history  convdomain.History
	tree     []convdomain.Row
	leaf     kernel.BranchID
	// active are the owner's runs that have not ended; running is the set
	// the last leaf read was given.
	active   []rundomain.Record
	running  map[kernel.BranchID]bool
	rowsErr  error
	ownerErr error
	pinned   map[kernel.BranchID]bool
	deleted  []kernel.BranchID
	delErr   error
	presets  map[agentdomain.PresetID]string
	items    map[inboxdomain.Seq]inboxdomain.Item
	models   []modelapp.ModelEntry
	lookups  int
	listings int
	// signed counts Sign calls; a key in unsignable fails. signPrefix defaults
	// to "https://signed/" when empty.
	signed     int
	unsignable map[string]bool
	signPrefix string
	// display holds the bytes HistoryBytes returns; nil leaves the inline
	// port unset, as for a deployment whose signed URLs are public.
	display map[string][]byte
	// mounted is each branch's machine; mine are the caller's machines.
	mounted  map[kernel.BranchID]kernel.MachineID
	mine     map[kernel.MachineID]bool
	mountErr error
}

func newWorld(t *testing.T) *world {
	return &world{t: t, owners: map[kernel.BranchID]kernel.OwnerID{"b1": owner, "b2": owner, "bx": "u2"},
		pinned: map[kernel.BranchID]bool{}, presets: map[agentdomain.PresetID]string{},
		items: map[inboxdomain.Seq]inboxdomain.Item{}, mounted: map[kernel.BranchID]kernel.MachineID{},
		mine: map[kernel.MachineID]bool{"m1": true, "m2": true}}
}

// fakeMount is SessionMachine over the world: a machine not the caller's
// is ErrForeignOwner, as environment reports it.
type fakeMount struct{ w *world }

func (f fakeMount) Get(_ context.Context, _ kernel.Principal, b kernel.BranchID) (kernel.MachineID, error) {
	return f.w.mounted[b], f.w.mountErr
}

func (f fakeMount) Set(_ context.Context, _ kernel.Principal, b kernel.BranchID, m kernel.MachineID) error {
	if f.w.mountErr != nil {
		return f.w.mountErr
	}
	if m != "" && !f.w.mine[m] {
		return envdomain.ErrForeignOwner
	}
	f.w.mounted[b] = m
	return nil
}

type (
	fakeRows    struct{ w *world }
	fakeRuns    struct{ w *world }
	fakeOwners  struct{ w *world }
	fakePin     struct{ w *world }
	fakeDelete  struct{ w *world }
	fakePresets struct{ w *world }
	fakeItems   struct{ w *world }
	fakeModels  struct{ w *world }
	fakeSigner  struct{ w *world }
	fakeInline  struct{ w *world }
)

func (f fakeInline) HistoryBytesBounded(_ context.Context, _ kernel.OwnerID, key string, maxBytes int64) ([]byte, error) {
	data, ok := f.w.display[key]
	if !ok {
		return nil, errors.New("cannot read")
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, nil
	}
	return data, nil
}

func (f fakeSigner) Sign(_ context.Context, o kernel.OwnerID, key string) (filesapp.Signed, error) {
	f.w.signed++
	if f.w.unsignable[key] {
		return filesapp.Signed{}, errors.New("cannot sign")
	}
	if f.w.signPrefix != "" {
		return filesapp.Signed{URL: f.w.signPrefix + key}, nil
	}
	return filesapp.Signed{URL: "https://signed/" + string(o) + "/" + key}, nil
}

func (f fakeRows) BranchRows(context.Context, kernel.OwnerID, kernel.BranchID) (convdomain.History, error) {
	return f.w.history, f.w.rowsErr
}

func (f fakeRows) BranchTreeRows(context.Context, kernel.OwnerID, kernel.BranchID) ([]convdomain.Row, error) {
	return f.w.tree, f.w.rowsErr
}

func (f fakeRows) BranchLeaf(_ context.Context, _ kernel.OwnerID, _ kernel.BranchID, running map[kernel.BranchID]bool) (kernel.BranchID, error) {
	f.w.running = running
	return f.w.leaf, f.w.rowsErr
}

func (f fakeRuns) Origin(context.Context, kernel.BranchID) (*execapp.SubagentOrigin, error) {
	return nil, nil
}
func (f fakeRuns) Get(context.Context, kernel.RunID) (rundomain.Record, error) {
	return rundomain.Record{}, rundomain.ErrRunNotFound
}
func (f fakeRuns) Active(context.Context, kernel.BranchID) (*rundomain.Record, error) {
	return nil, nil
}
func (f fakeRuns) Last(context.Context, kernel.BranchID) (*rundomain.Record, error) {
	return nil, nil
}
func (f fakeRuns) LastAgent(context.Context, kernel.TreeID, kernel.BranchID) (*rundomain.Record, error) {
	return nil, nil
}
func (f fakeRuns) ByAdmitKey(context.Context, kernel.OwnerID, rundomain.AdmitKey) (*rundomain.Record, error) {
	return nil, nil
}

func (f fakeRuns) ListActive(context.Context, kernel.OwnerID) ([]rundomain.Record, error) {
	return f.w.active, nil
}

func (f fakeOwners) BranchOwner(_ context.Context, b kernel.BranchID) (kernel.OwnerID, error) {
	if f.w.ownerErr != nil {
		return "", f.w.ownerErr
	}
	o, ok := f.w.owners[b]
	if !ok {
		return "", kit.ErrNoBranch
	}
	return o, nil
}

func (f fakePin) Do(_ context.Context, _ kernel.OwnerID, b kernel.BranchID, on bool) error {
	f.w.pinned[b] = on
	return nil
}

func (f fakeDelete) Delete(_ context.Context, _ kernel.OwnerID, b kernel.BranchID) error {
	f.w.deleted = append(f.w.deleted, b)
	return f.w.delErr
}

func (f fakePresets) Do(_ context.Context, _ kernel.Principal, id agentdomain.PresetID) (agentdomain.PresetView, error) {
	f.w.lookups++
	name, ok := f.w.presets[id]
	if !ok {
		return agentdomain.PresetView{}, agentdomain.ErrPresetNotFound
	}
	return agentdomain.PresetView{Spec: agentdomain.Spec{Name: name}}, nil
}

func (f fakeItems) Do(_ context.Context, _ kernel.Principal, _ kernel.BranchID, seq inboxdomain.Seq) (inboxdomain.Item, error) {
	it, ok := f.w.items[seq]
	if !ok {
		return inboxdomain.Item{}, inboxdomain.ErrInvalidSnapshot
	}
	return it, nil
}

func (f fakeModels) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	f.w.listings++
	return f.w.models, nil
}

// handler serves the routes as the caller (owner) over the fakes.
func (w *world) handler() http.Handler {
	d := &deps{rows: fakeRows{w}, queries: runapp.NewQueries(fakeRuns{w}), branches: w.branches, pin: fakePin{w}, del: fakeDelete{w}, owners: fakeOwners{w}, presets: fakePresets{w},
		items: fakeItems{w}, models: fakeModels{w}, files: fakeSigner{w}, registry: wire.NewRegistry(), mount: fakeMount{w},
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if w.display != nil {
		d.inline = fakeInline{w}
	}
	mux := http.NewServeMux()
	d.register(mux)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(rw, r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: owner})))
	})
}

// do sends one request and decodes a JSON answer into out (nil skips).
func (w *world) do(method, path, body string, out any) int {
	w.t.Helper()
	rec := httptest.NewRecorder()
	w.handler().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			w.t.Fatalf("%s %s: %q: %v", method, path, rec.Body.String(), err)
		}
	}
	return rec.Code
}

// node is a stored node of role with text content.
func node(id string, role wire.Role, text string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: role, Parts: wire.Parts{wire.Text{Text: text}}}
}
