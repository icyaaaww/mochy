package wire

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"context"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
)

// modelsRig is the compat model routes over the real stack on one engine.
type modelsRig struct {
	s *stack
	h http.Handler
}

func newModelsRig(t *testing.T, db store.DB, deploy *DeployConfig) *modelsRig {
	t.Helper()
	plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
	s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), Options{Deploy: deploy}, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &modelsRig{s: s, h: s.compatAPI(func() bool { return false })}
}

// reply is one answer: its status, raw body and decoded JSON.
type reply struct {
	code int
	raw  string
	obj  map[string]any
	list []any
}

// do sends method path with body (nil sends none) as owner.
func (g *modelsRig) do(t *testing.T, owner kernel.OwnerID, method, path string, body any) reply {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: owner}))
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	out := reply{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.obj)
	_ = json.Unmarshal(rec.Body.Bytes(), &out.list)
	return out
}

// want fails unless the reply has status code.
func (r reply) want(t *testing.T, what string, code int) reply {
	t.Helper()
	if r.code != code {
		t.Fatalf("%s = %d %s, want %d", what, r.code, r.raw, code)
	}
	return r
}

// ids are the "id" fields of a list reply, in order.
func (r reply) ids() []string {
	var out []string
	for _, e := range r.list {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m["id"].(string))
		}
	}
	return out
}

// find is the list entry with id, or nil.
func (r reply) find(id string) map[string]any {
	for _, e := range r.list {
		if m, ok := e.(map[string]any); ok && m["id"] == id {
			return m
		}
	}
	return nil
}

// machine stores a paired, offline machine of owner and returns its id;
// revoke revokes it.
func (g *modelsRig) machine(t *testing.T, owner kernel.OwnerID, id string, revoke bool) string {
	t.Helper()
	ev := machinedomain.MachinePaired{Owner: owner, MachineID: kernel.MachineID(id),
		PublicKey: []byte("0123456789abcdef0123456789abcdef"), Fingerprint: machinedomain.Fingerprint("fp-" + id), Name: id}
	m := machinedomain.NewPairedMachine(ev)
	if err := g.s.DB.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		return g.s.Machine.Store.Bind(tx).CreateMachine(m)
	}); err != nil {
		t.Fatal(err)
	}
	if revoke {
		if err := g.s.Machine.Service.RevokeMachine(t.Context(), kernel.Principal{Owner: owner}, m.ID()); err != nil {
			t.Fatal(err)
		}
	}
	return id
}
