package machines_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/host/compat/machines"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
)

type plainSealer struct{}

func (plainSealer) Seal(domain.CallID, http.Header) (domain.SealedHeaders, error) { return nil, nil }
func (plainSealer) Open(domain.CallID, domain.SealedHeaders) (http.Header, error) { return nil, nil }

type fixture struct {
	svc *app.Service
	h   http.Handler
}

func newFixture(t *testing.T, cfg app.PairingConfig) *fixture {
	t.Helper()
	db, err := sqlite.Open(t.Context(), "sqlite:"+t.TempDir(), []store.Migrations{machinesql.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := machinesql.New(db)
	v := domain.ProtocolVersion{Major: 1}
	svc, err := app.New(app.Config{Tx: db, Bind: st.Bind, Reader: st, Wakeups: st, Sealer: plainSealer{}, Holds: db.Process(),
		Clock: wallclock.Clock{}, Supported: domain.Supported{Min: v, Max: v}, Pairing: cfg})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	machines.Register(mux, kit.Services{Machines: kit.Machines{Service: svc, DownloadURL: "https://dl.example/mochy"}})
	return &fixture{svc: svc, h: mux}
}

func (f *fixture) do(t *testing.T, method, path, owner string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if owner != "" {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: kernel.OwnerID(owner), Subject: owner + "-sub", DisplayName: owner}))
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if out != nil && w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %s: %v", method, path, w.Body.Bytes(), err)
		}
	}
	return w.Code
}

// start opens a pairing as a daemon would and returns it with its key.
func (f *fixture) start(t *testing.T) (app.StartedPairing, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sp, err := f.svc.StartPairing(context.Background(), domain.PublicKey(pub), domain.Metadata{Hostname: "box", OS: "linux", Arch: "arm64", DaemonVersion: "0.7.0"}, "ip")
	if err != nil {
		t.Fatal(err)
	}
	return sp, priv
}

func (f *fixture) finalize(t *testing.T, sp app.StartedPairing, priv ed25519.PrivateKey) kernel.MachineID {
	t.Helper()
	id, err := f.svc.FinalizePairing(context.Background(), sp.ID, ed25519.Sign(priv, domain.PairSigningBytes(sp.ID, domain.PairActionFinalize)))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type view struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	OS            string  `json:"os"`
	Arch          string  `json:"arch"`
	Hostname      string  `json:"hostname"`
	Fingerprint   string  `json:"fingerprint"`
	ClientVersion string  `json:"client_version"`
	Online        bool    `json:"online"`
	Models        bool    `json:"supports_model_requests"`
	CreatedAt     string  `json:"created_at"`
	LastSeenAt    *string `json:"last_seen_at"`
}

// The daemon shows the approving account by the email its login reported,
// and by its name when the login reported none.
func TestPairingApproverIsTheLoginEmail(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	for _, c := range []struct{ email, want string }{{"alice@example.com", "alice@example.com"}, {"", "alice"}} {
		sp, priv := f.start(t)
		ctx := identity.WithPrincipal(t.Context(), kernel.Principal{Owner: "alice", Subject: "alice-sub", DisplayName: "alice"})
		ctx = identity.WithExternal(ctx, identity.External{Subject: "alice-sub", Profile: identity.ProfileClaims{Email: c.email}})
		b, _ := json.Marshal(map[string]string{"code": sp.Code.Display(), "name": "Work"})
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/machines/pair/confirm", bytes.NewReader(b))
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("confirm = %d %s", w.Code, w.Body)
		}
		st, _ := f.svc.PollPairing(context.Background(), sp.ID, ed25519.Sign(priv, domain.PairSigningBytes(sp.ID, domain.PairActionPoll)))
		if st.Approver != c.want {
			t.Fatalf("approver %q, want %q", st.Approver, c.want)
		}
	}
}

// The web side of pairing end to end on the old routes: preview by code,
// approve, and the finalized machine in the list with the old fields;
// rename and revoke; another account sees none of it.
func TestPairingRoundTrip(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	sp, priv := f.start(t)
	var pv struct {
		Code, Hostname, OS, Arch, Fingerprint string
		ClientVersion                         string `json:"client_version"`
		ExpiresAt                             string `json:"expires_at"`
	}
	if code := f.do(t, http.MethodGet, "/v1/machines/pair/"+strings.ToLower(sp.Code.Display()), "alice", nil, &pv); code != http.StatusOK ||
		pv.Code != sp.Code.Display() || pv.Hostname != "box" || pv.Arch != "arm64" || pv.ClientVersion != "0.7.0" ||
		!strings.HasPrefix(pv.Fingerprint, "SHA256:") || pv.ExpiresAt == "" {
		t.Fatalf("preview = %d %+v", code, pv)
	}
	var ok struct{ Status string }
	if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"code": sp.Code.Display(), "name": "Work"}, &ok); code != http.StatusOK || ok.Status != "confirmed" {
		t.Fatalf("confirm = %d %+v", code, ok)
	}
	if st, _ := f.svc.PollPairing(context.Background(), sp.ID, ed25519.Sign(priv, domain.PairSigningBytes(sp.ID, domain.PairActionPoll))); st.Approver != "alice" {
		t.Fatalf("approver %q, want the account's label", st.Approver)
	}
	id := f.finalize(t, sp, priv)
	var list struct{ Machines []view }
	f.do(t, http.MethodGet, "/v1/machines", "alice", nil, &list)
	if len(list.Machines) != 1 {
		t.Fatalf("list %+v", list)
	}
	m := list.Machines[0]
	if m.ID != string(id) || m.Name != "Work" || m.Hostname != "box" || m.OS != "linux" || m.Arch != "arm64" ||
		m.ClientVersion != "0.7.0" || m.Online || m.Models || m.CreatedAt == "" || m.LastSeenAt != nil {
		t.Fatalf("machine %+v", m)
	}
	var renamed view
	if code := f.do(t, http.MethodPatch, "/v1/machines/"+string(id), "alice", map[string]string{"name": " Laptop\u200b "}, &renamed); code != http.StatusOK || renamed.Name != "Laptop" {
		t.Fatalf("rename = %d %+v", code, renamed)
	}
	if code := f.do(t, http.MethodPatch, "/v1/machines/"+string(id), "alice", map[string]string{"name": "\u200b"}, nil); code != http.StatusBadRequest {
		t.Fatalf("empty name = %d", code)
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		if code := f.do(t, method, "/v1/machines/"+string(id), "mallory", map[string]string{"name": "x"}, nil); code != http.StatusNotFound {
			t.Fatalf("%s by another account = %d", method, code)
		}
	}
	f.do(t, http.MethodGet, "/v1/machines", "mallory", nil, &list)
	if len(list.Machines) != 0 {
		t.Fatalf("another account lists %+v", list)
	}
	if code := f.do(t, http.MethodDelete, "/v1/machines/"+string(id), "alice", nil, nil); code != http.StatusNoContent {
		t.Fatalf("revoke = %d", code)
	}
	if code := f.do(t, http.MethodDelete, "/v1/machines/"+string(id), "alice", nil, nil); code != http.StatusNotFound {
		t.Fatalf("revoke again = %d, want the old 404", code)
	}
	f.do(t, http.MethodGet, "/v1/machines", "alice", nil, &list)
	if len(list.Machines) != 0 {
		t.Fatalf("revoked still listed %+v", list)
	}
}

// The verify URL's token names the pairing without anything to type.
func TestPairingByLink(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	sp, priv := f.start(t)
	if code := f.do(t, http.MethodGet, "/v1/machines/pair?token="+string(sp.Token), "alice", nil, nil); code != http.StatusOK {
		t.Fatalf("preview by token = %d", code)
	}
	if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"token": string(sp.Token)}, nil); code != http.StatusOK {
		t.Fatalf("confirm by token = %d", code)
	}
	st, _ := f.svc.PollPairing(context.Background(), sp.ID, ed25519.Sign(priv, domain.PairSigningBytes(sp.ID, domain.PairActionPoll)))
	if st.Via != domain.PairViaLink || st.Name != "box" {
		t.Fatalf("poll %+v", st)
	}
	if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"token": string(sp.Token)}, nil); code != http.StatusNotFound {
		t.Fatalf("token reused = %d", code)
	}
}

// Port of TestAPI_PairingMalformedNamesNotFound (web side): a code of the
// wrong shape is 404; both or neither of code and token is 400.
func TestPairingMalformedNamesNotFound(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	for _, path := range []string{"/v1/machines/pair/ABCD%00EFG", "/v1/machines/pair/ABCD-EFGU", "/v1/machines/pair/ABCD-EFG",
		"/v1/machines/pair/ABCD-EFGH", "/v1/machines/pair?token=zz"} {
		if code := f.do(t, http.MethodGet, path, "alice", nil, nil); code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, code)
		}
	}
	if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"code": "ABCD\x00EFG"}, nil); code != http.StatusNotFound {
		t.Fatalf("confirm with NUL = %d", code)
	}
	for _, body := range []map[string]string{{}, {"code": "ABCD-EFGH", "token": strings.Repeat("a", 64)}} {
		var e map[string]string
		if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", body, &e); code != http.StatusBadRequest {
			t.Fatalf("confirm %v = %d %v", body, code, e)
		}
	}
}

// The account's machine limit answers 409 with the old message.
func TestPairingMachineLimit(t *testing.T) {
	f := newFixture(t, app.PairingConfig{MaxMachinesPerUser: 1})
	sp, priv := f.start(t)
	f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"code": string(sp.Code)}, nil)
	f.finalize(t, sp, priv)
	next, _ := f.start(t)
	var e map[string]string
	if code := f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"code": string(next.Code)}, &e); code != http.StatusConflict ||
		e["error"] != "machine limit reached (1)" {
		t.Fatalf("over the limit = %d %v", code, e)
	}
}

func TestInstallTellsDownloadURL(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	var out map[string]string
	if code := f.do(t, http.MethodGet, "/v1/machines/install", "alice", nil, &out); code != http.StatusOK || out["download_url"] != "https://dl.example/mochy" {
		t.Fatalf("install = %d %v", code, out)
	}
}

func TestRequiresAuthentication(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	for _, path := range []string{"/v1/machines", "/v1/machines/install", "/v1/machines/pair/ABCD-EFGH"} {
		if code := f.do(t, http.MethodGet, path, "", nil, nil); code != http.StatusUnauthorized {
			t.Fatalf("%s without a caller = %d", path, code)
		}
	}
}

// Without user machines the routes are not mounted.
func TestOffMountsNothing(t *testing.T) {
	mux := http.NewServeMux()
	machines.Register(mux, kit.Services{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/machines", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("off = %d", w.Code)
	}
}

// On a server that is its own only machine (the desktop) nothing can pair:
// the paired list is empty and the pairing, rename and revoke routes are absent.
func TestHostOnlyServer(t *testing.T) {
	f := newFixture(t, app.PairingConfig{})
	mux := http.NewServeMux()
	machines.Register(mux, kit.Services{Machines: kit.Machines{Service: f.svc, HostOnly: true}})
	f.h = mux
	id, err := f.svc.RegisterLocal(t.Context(), "alice", "install1", domain.Metadata{Hostname: "mac", OS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Machines []view }
	if code := f.do(t, http.MethodGet, "/v1/machines", "alice", nil, &list); code != http.StatusOK || len(list.Machines) != 0 {
		t.Fatalf("paired list = %d %+v; want empty", code, list)
	}
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/v1/machines/install"},
		{http.MethodGet, "/v1/machines/pair/ABCD-EFGH"},
		{http.MethodPost, "/v1/machines/pair/confirm"},
		{http.MethodPatch, "/v1/machines/" + string(id)},
		{http.MethodDelete, "/v1/machines/" + string(id)},
	} {
		if code := f.do(t, r.method, r.path, "alice", map[string]string{"name": "x"}, nil); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d; want it absent", r.method, r.path, code)
		}
	}
}
