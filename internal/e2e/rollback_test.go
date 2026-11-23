//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity/oidc/oidctest"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	workdata "github.com/mochyai/mochy/internal/work/data"
)

// PrevServerEnv names a server binary built from the previous release;
// scripts/rollback-check.sh builds one and sets it.
const PrevServerEnv = "MOCHY_PREV_SERVER"

// TicketServerEnv names the last release before the login rewrite, the
// one that still exchanged identity tickets and read the profile's
// authority and avatar columns; scripts/rollback-check.sh builds it from
// the commit that removed app/ticket.go and sets it.
const TicketServerEnv = "MOCHY_TICKET_SERVER"

// TestRollbackCompat: a release that fails its readiness gate is rolled
// back to the previous image after its migrations already ran, so the
// previous binary must still serve the database this build migrated. The
// previous release writes a conversation; this build migrates the
// database and continues it; the previous release, started again, reads
// both turns, continues the branch and starts a new tree. Migrations
// therefore only expand: what the previous release still reads or writes
// is dropped one release later. Each release also pairs a computer the
// others must list: machine rows are read with their connection state.
func TestRollbackCompat(t *testing.T) {
	prev := os.Getenv(PrevServerEnv)
	if prev == "" {
		t.Skip(PrevServerEnv + " is not set; scripts/rollback-check.sh builds the previous release and sets it")
	}
	dsn := pgEngine.dsn(t)
	up := fakeoai.New(t, fakeoai.Text("one"), fakeoai.Text("two"), fakeoai.Text("three"), fakeoai.Text("four"))
	dir := t.TempDir()
	machines := machinesConfig(t, 120)

	old := startServerBin(t, prev, "previous", dsn, filepath.Join(dir, "previous"), machines...)
	old.preAPI = isPreAPI(old)
	preset := old.configure(up)
	first := old.newTree(preset, "hi")
	old.follow(first.Exec, "").toEnd(t)
	oldPC := pairComputer(t, old)
	old.terminate()

	cur := startServer(t, "current", dsn, filepath.Join(dir, "current"), machines...)
	if got := texts(cur.history(first.Branch)); got != "hi|one" {
		t.Fatalf("this build reads the previous release's history as %q", got)
	}
	cur.follow(cur.send(first.Branch, preset, "again").Exec, "").toEnd(t)
	curPC := pairComputer(t, cur)
	if got := machineIDs(cur); !slices.Contains(got, oldPC.id) || !slices.Contains(got, curPC.id) {
		t.Fatalf("this build lists the machines %v, want %s and %s", got, oldPC.id, curPC.id)
	}
	cur.terminate()

	back := startServerBin(t, prev, "rolled back", dsn, filepath.Join(dir, "back"), machines...)
	back.preAPI = isPreAPI(back)
	if got := texts(back.history(first.Branch)); got != "hi|one|again|two" {
		t.Fatalf("after the rollback the history reads %q", got)
	}
	if got := machineIDs(back); !slices.Contains(got, oldPC.id) || !slices.Contains(got, curPC.id) {
		t.Fatalf("after the rollback the machines read %v, want %s and %s", got, oldPC.id, curPC.id)
	}
	back.follow(back.send(first.Branch, preset, "back").Exec, "").toEnd(t)
	if got := texts(back.history(first.Branch)); got != "hi|one|again|two|back|three" {
		t.Fatalf("after the rollback's turn the history reads %q", got)
	}
	tree := back.newTree(preset, "new")
	back.follow(tree.Exec, "").toEnd(t)
	if got := texts(back.history(tree.Branch)); got != "new|four" {
		t.Fatalf("a tree started after the rollback reads %q", got)
	}
	back.terminate()
}

// TestRollbackIdentityCompat: the release before the login rewrite still
// exchanged one-time stream tickets and read the profile's authority and
// avatar columns. A rollback onto it must keep working after this build
// migrated the database, so this release logs in and exchanges a ticket
// first, this build migrates and writes the account row back, and the
// ticket-era release then logs in, reads the profile and exchanges and
// redeems a ticket again. The ticket is one-time: a second redemption is
// refused.
func TestRollbackIdentityCompat(t *testing.T) {
	bin := os.Getenv(TicketServerEnv)
	if bin == "" {
		t.Skip(TicketServerEnv + " is not set; scripts/rollback-check.sh builds the last ticket-era release and sets it")
	}
	dsn := pgEngine.dsn(t)
	idp := oidctest.New(t, time.Now)
	const sub = "u-legacy"
	idp.SetAvatar(sub, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDRlegacy"))
	idp.SetUser(sub, oidctest.User{Name: "Ann", Email: "ann@example.com", Picture: idp.AvatarURL(sub)})
	dir := t.TempDir()
	conf := authConf(t, idp, sub)

	old := startServerBin(t, bin, "ticket era", dsn, filepath.Join(dir, "old"), "-conf", conf)
	ticketEraLogin(t, old, idp, sub, "Ann")
	old.terminate()

	current := startServer(t, "current", dsn, filepath.Join(dir, "current"), "-conf", conf)
	addr := strings.TrimPrefix(current.client.base, "http://")
	session := login(t, idp, addr, addr, sub)
	if code, body := browser(newClient(t, addr, ""), session, nil)(http.MethodGet, "/api/auth/userinfo"); code != http.StatusOK ||
		!strings.Contains(string(body), `"name":"Ann"`) {
		t.Fatalf("this build reads the ticket-era profile as %d %s", code, body)
	}
	current.terminate()

	back := startServerBin(t, bin, "rolled back", dsn, filepath.Join(dir, "back"), "-conf", conf)
	ticketEraLogin(t, back, idp, sub, "Ann")
	back.terminate()
}

// authConf writes the old auth block pointing at idp and returns its path.
func authConf(t *testing.T, idp *oidctest.IdP, admin string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "auth:\n  enabled: true\n  provider: " + idp.URL() + "\n  client_id: " + oidctest.ClientID +
		"\n  frontend_url: https://app.example\n  admin_subs: [" + admin + "]\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// ticketEraLogin logs in on a ticket-era server, reads the caller's
// profile and its avatar, then exchanges a stream ticket and redeems it
// once; the redeem is repeated and must be refused.
func ticketEraLogin(t *testing.T, p *proc, idp *oidctest.IdP, sub, name string) {
	t.Helper()
	addr := strings.TrimPrefix(p.client.base, "http://")
	cookies := ticketEraSession(t, addr, idp, sub)
	if code, body := ticketEraCall(t, addr, http.MethodGet, "/api/auth/userinfo", cookies); code != http.StatusOK ||
		!strings.Contains(string(body), `"name":"`+name+`"`) {
		t.Fatalf("the ticket-era release reads the profile as %d %s", code, body)
	}
	if code, body := ticketEraCall(t, addr, http.MethodGet, "/api/v1/user/"+sub+"/avatar", cookies); code != http.StatusOK || len(body) == 0 {
		t.Fatalf("the ticket-era release reads the avatar as %d (%d bytes)", code, len(body))
	}
	code, body := ticketEraCall(t, addr, http.MethodPost, "/auth/ticket", cookies)
	var issued struct {
		Ticket string `json:"ticket"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &issued) != nil || issued.Ticket == "" {
		t.Fatalf("the ticket-era release issues a ticket as %d %s", code, body)
	}
	if code := redeemTicket(t, addr, issued.Ticket); code != http.StatusOK {
		t.Fatalf("the ticket-era release redeems its ticket as %d", code)
	}
	if code := redeemTicket(t, addr, issued.Ticket); code != http.StatusUnauthorized {
		t.Fatalf("a redeemed ticket works again: %d", code)
	}
}

// ticketEraSession runs the old login and returns its session cookies.
func ticketEraSession(t *testing.T, addr string, idp *oidctest.IdP, sub string) []*http.Cookie {
	t.Helper()
	l := get(t, "http://"+addr+"/api/auth/login?return_to=/chat", nil)
	if l.StatusCode != http.StatusFound || !strings.HasPrefix(l.Header.Get("Location"), idp.URL()) {
		t.Fatalf("ticket-era login = %d to %q", l.StatusCode, l.Header.Get("Location"))
	}
	back, err := url.Parse(idp.Approve(l.Header.Get("Location"), sub))
	if err != nil {
		t.Fatal(err)
	}
	cb := get(t, "http://"+addr+back.Path+"?"+back.RawQuery, l.Cookies())
	if cb.StatusCode != http.StatusFound {
		t.Fatalf("ticket-era callback = %d", cb.StatusCode)
	}
	cookies := cb.Cookies()
	for _, c := range cookies {
		if c.Name == "id_token" && c.Value != "" {
			return cookies
		}
	}
	t.Fatalf("ticket-era callback set no id_token: %v", cookies)
	return nil
}

// ticketEraCall is one request carrying the ticket-era session cookies.
func ticketEraCall(t *testing.T, addr, method, path string, cookies []*http.Cookie) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

// redeemTicket opens the activity stream with a one-time ticket and closes
// it as soon as it answers; 401 is a refused ticket.
func redeemTicket(t *testing.T, addr, ticket string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/activity/stream?ticket="+url.QueryEscape(ticket), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// isPreAPI reports whether p predates the unified /api/ mount of native routes
// (which also added /api/capabilities).
func isPreAPI(p *proc) bool {
	code, _ := p.do(http.MethodGet, "/api/capabilities", nil)
	return code == http.StatusNotFound
}

// machineIDs lists the ids of the user's machines.
func machineIDs(p *proc) []string {
	var out struct {
		Machines []struct {
			ID string `json:"id"`
		} `json:"machines"`
	}
	p.call(http.MethodGet, "/api/v1/machines", nil, http.StatusOK, &out)
	var ids []string
	for _, m := range out.Machines {
		ids = append(ids, m.ID)
	}
	return ids
}

// TestSchemaAheadStaysReady: a server started on a database whose ledger
// holds a migration it does not know (as after a rollback past a release
// that migrated) logs it, stays ready and lists the component in /readyz's
// schema_ahead; on a level database the list is empty.
func TestSchemaAheadStaysReady(t *testing.T) {
	dsn := pgEngine.dsn(t)
	dir := t.TempDir()
	first := startServer(t, "first", dsn, filepath.Join(dir, "first"))
	if got := schemaAhead(t, first); len(got) != 0 {
		t.Fatalf("level database: schema_ahead %v", got)
	}
	first.terminate()

	db, err := pg.Open(t.Context(), dsn, []store.Migrations{workdata.Migrations()})
	if err != nil {
		t.Fatal(err)
	}
	var top int
	err = db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		q := query.Of(tx)
		if err := q.QueryRow(`SELECT max(version) FROM store_migrations WHERE engine = 'pg' AND component = 'work'`).Scan(&top); err != nil {
			return err
		}
		_, err := q.Exec(`INSERT INTO store_migrations (engine, component, version, name, checksum) VALUES ('pg', 'work', ?, 'newer', 'x')`, top+1)
		return err
	})
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}

	back := startServer(t, "older", dsn, filepath.Join(dir, "older"))
	got := schemaAhead(t, back)
	if len(got) != 1 || got[0].Component != "work" || got[0].Applied != top+1 || got[0].Known != top {
		t.Fatalf("schema_ahead %+v, want work at %d over %d", got, top+1, top)
	}
	back.terminate()
}

// schemaAhead reads /readyz, which must answer 200.
func schemaAhead(t *testing.T, p *proc) []store.SchemaAhead {
	t.Helper()
	code, body := p.do(http.MethodGet, "/readyz", nil)
	var r struct {
		SchemaAhead *[]store.SchemaAhead `json:"schema_ahead"`
	}
	if err := json.Unmarshal(body, &r); err != nil || code != http.StatusOK || r.SchemaAhead == nil {
		t.Fatalf("readyz %d %s (%v), want 200 with schema_ahead", code, body, err)
	}
	return *r.SchemaAhead
}
