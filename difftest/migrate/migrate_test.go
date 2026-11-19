package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mochyai/difftest/compare"
	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/newsys"
	"github.com/mochyai/difftest/norm"
	"github.com/mochyai/difftest/oldsys"
	"github.com/mochyai/difftest/scenario"
)

// The users of the OIDC deployment: alice's sub is a well-formed id, so
// she keeps her hash; bob's is not (another IdP's form).
const (
	alice = "310492837465019283"
	bob   = "auth0|bob"
)

// oldKey is the first deployment's PROVIDER_ENCRYPTION_KEY.
const oldKey = "8c5e1f0a9b2d4c6e8f0a1b3c5d7e9f1a2b4c6d8e0f1a3b5c7d9e1f3a5b7c9d1e"

// env is where a migration test runs. The old checkout is DIFFTEST_OLD_SRC,
// as for every other difftest target. Without one the test skips, unless
// DIFFTEST_REQUIRE_OLD=1 (make migrate, CI): a gate that skips passes on
// nothing, so there it fails.
func env(t *testing.T) (oldSrc, newSrc, cache, admin string) {
	if testing.Short() {
		t.Skip("runs the old server, the import and the new server")
	}
	oldSrc = os.Getenv("DIFFTEST_OLD_SRC")
	if oldSrc == "" {
		oldSrc = "../../../devops-backend-9fe5a2d-ro"
	}
	if _, err := os.Stat(oldSrc); err != nil {
		if os.Getenv("DIFFTEST_REQUIRE_OLD") == "1" {
			t.Fatalf("no old checkout at %s (DIFFTEST_OLD_SRC), and DIFFTEST_REQUIRE_OLD=1", oldSrc)
		}
		t.Skipf("no old checkout at %s (DIFFTEST_OLD_SRC)", oldSrc)
	}
	newSrc = os.Getenv("DIFFTEST_NEW_SRC")
	if newSrc == "" {
		newSrc = "../../mochy"
	}
	admin = os.Getenv("DIFFTEST_PG_ADMIN_DSN")
	if admin == "" {
		admin = oldsys.DefaultAdminDSN
	}
	cache, _ = filepath.Abs("../.cache")
	return oldSrc, newSrc, cache, admin
}

// TestImportOIDC: two OIDC users' history written by the old server, the
// old system's later shapes made by hand, imported by the new server; both systems
// answer the same reads and the same model calls. alice's hash upstream
// is the old one, bob's is new; alice's own channel sends her key; her
// channel on a computer the import does not pair is imported unbound.
func TestImportOIDC(t *testing.T) {
	c := migration{t: t, name: "oidc", key: oldKey, users: []string{alice, bob}, admin: alice, rehearse: alice}
	c.write = writeOIDC
	c.replies = oidcReplies
	c.shapes = historicSQL
	c.reads = func(w *written) reads {
		return reads{users: c.users, admin: alice, w: w, cont: "long", sends: [][2]string{{"own", "own"}, {"bob", "bob"}}}
	}
	res := c.run()
	if res == nil {
		return
	}
	hashes := map[string][2]string{}
	for i, side := range [][]fakeup.Request{res.oldUp, res.newUp} {
		for _, r := range side {
			if r.Lane == "bob" || r.Lane == "long" {
				h := hashes[r.Lane]
				h[i] = r.User
				hashes[r.Lane] = h
			}
			if r.Lane == "own" && r.Key != "sk-alice-own" {
				t.Errorf("side %d: alice's own channel sent key %q", i, r.Key)
			}
		}
	}
	if h := hashes["long"]; h[0] == "" || h[0] != h[1] {
		t.Errorf("alice's hash upstream: old %q, new %q; want the same", h[0], h[1])
	}
	if h := hashes["bob"]; h[0] == "" || h[1] == "" || h[0] == h[1] {
		t.Errorf("bob's hash upstream: old %q, new %q; want a new one", h[0], h[1])
	}
	if n, _ := res.report["unbound_channels"].(float64); n != 1 {
		t.Errorf("unbound channels: %v, want alice's machine channel", res.report["unbound_channels"])
	}
	for _, a := range res.report["accounts"].([]any) {
		m := a.(map[string]any)
		if want := m["user"] == alice; m["hash_kept"] != want {
			t.Errorf("account %v: hash_kept %v, want %v", m["user"], m["hash_kept"], want)
		}
	}
}

// TestImportOlderRelease: the auth-off user's history with an image in the
// old file store, then the database taken back to an older release's
// shapes; the old key comes from the DSN. The import reads those shapes
// as the old backfills left them, which the old server, started again,
// makes them.
func TestImportOlderRelease(t *testing.T) {
	c := migration{t: t, name: "older", users: []string{local}, blobs: true}
	c.write = writeLocal
	c.replies = localReplies
	c.shapes = olderReleaseSQL
	c.reads = func(w *written) reads {
		return reads{users: c.users, w: w, cont: "long", sends: [][2]string{{"chat", "local-send"}}}
	}
	res := c.run()
	if res == nil {
		return
	}
	if n, _ := res.report["memory_files"].(float64); n != 1 {
		t.Errorf("memory files imported: %v, want 1", res.report["memory_files"])
	}
	if n, _ := res.report["images"].(float64); n < 1 {
		t.Errorf("images imported: %v, want the stored one", res.report["images"])
	}
}

// migration is one database's write, import and comparison.
type migration struct {
	t       *testing.T
	name    string
	key     string // the old PROVIDER_ENCRYPTION_KEY; "" derives it from the DSN
	users   []string
	admin   string
	blobs   bool
	write   func(context.Context, *client, *fakeup.Server) (*written, error)
	replies func(*fakeup.Server)
	shapes  func(*written) []string
	reads   func(*written) reads
	// rehearse, when set, is the user the rehearsal reads run as at the
	// end, on both systems running again.
	rehearse string
}

// rehearsal runs the reads of a production rehearsal (rehearse) on both
// systems started again on their databases, as the operator runs them.
func (m migration) rehearsal(ctx context.Context, oldBin, newBin, dir, dsnOld, dsnNew, root string, d deployment, oldToken, newToken string) {
	t := m.t
	old, err := startOld(ctx, oldBin, filepath.Join(dir, "old-rehearsal"), dsnOld, m.key, d)
	if err != nil {
		t.Fatal(err)
	}
	defer old.stop()
	cur, _, err := startNew(ctx, newBin, filepath.Join(dir, "new"), dsnNew, root, d)
	if err != nil {
		t.Fatal(err)
	}
	defer cur.stop()
	n, report, ok, err := rehearse(ctx, old.base, cur.base, oldToken, newToken, m.admin == m.rehearse, "", leftOut{})
	if err != nil {
		t.Fatal(err)
	}
	if !ok || n == 0 {
		t.Errorf("the rehearsal reads of %d sessions differ:\n%s", n, report)
	}
}

type result struct {
	report       map[string]any
	oldUp, newUp []fakeup.Request
}

func (m migration) run() *result {
	t := m.t
	oldSrc, newSrc, cache, admin := env(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	oldBins, err := oldsys.Build(oldSrc, cache)
	if err != nil {
		t.Fatal(err)
	}
	newBin, err := newsys.Build(newSrc, cache)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	up, err := fakeup.Start(scenario.Model)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	d := deployment{upstream: up.URL(), admin: m.admin}
	tokens := map[string]string{}
	var p *idp
	if m.admin != "" {
		var err error
		if p, err = newIdP(); err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		d.issuer = p.URL()
		for _, u := range m.users {
			if tokens[u], err = p.token(u, "User "+strings.SplitN(u, "|", 2)[0]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m.blobs {
		// The old file store opens only an existing directory: made now,
		// the writer stores the image by key and registers the s3 group,
		// as the reader later does.
		d.blobDir = filepath.Join(dir, "old-blobs")
		if err := os.MkdirAll(d.blobDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dsnA, dropA, err := oldsys.CreateDB(ctx, admin, "migrate_"+m.name+"_old")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dropA(context.Background()) }()

	// Write through the old server, then make the historic shapes.
	m.replies(up)
	old, err := startOld(ctx, oldBins.Server, filepath.Join(dir, "old-writer"), dsnA, m.key, d)
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.write(ctx, newClient(old.base, tokens), up)
	old.stop()
	if err != nil {
		t.Fatalf("%v\nold log:\n%s", err, tail(old.log))
	}
	if err := execAll(ctx, dsnA, m.shapes(w)); err != nil {
		t.Fatal(err)
	}
	if m.blobs {
		if err := memoryFile(d.blobDir); err != nil {
			t.Fatal(err)
		}
	}
	// Import a copy, as an operator imports a copy of production.
	dsnB, dropB, err := copyDB(ctx, admin, dsnA, "migrate_"+m.name+"_copy")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dropB(context.Background()) }()
	dsnNew, dropNew, err := oldsys.CreateDB(ctx, admin, "migrate_"+m.name+"_new")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dropNew(context.Background()) }()
	newDir := filepath.Join(dir, "new")
	root := ""
	if m.key != "" {
		root = m.key
	}
	blobURL := ""
	if m.blobs {
		blobURL = "file://" + d.blobDir
	}
	rep, err := importV0(ctx, newBin.Server, newDir, dsnB, dsnA, m.key, dsnNew, root, blobURL, d)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	t.Logf("import report:\n%s", raw)
	if rep["exit_code"] != 0 {
		t.Errorf("the import reported problems")
	}

	// The same reads on both systems.
	r := m.reads(w)
	mark := len(up.Requests())
	readReplies(up, r)
	old, err = startOld(ctx, oldBins.Server, filepath.Join(dir, "old-reader"), dsnA, m.key, d)
	if err != nil {
		t.Fatal(err)
	}
	oc := newClient(old.base, tokens)
	err = r.run(ctx, oc)
	old.stop()
	if err != nil {
		t.Fatalf("old reads: %v\nlog:\n%s", err, tail(old.log))
	}
	oldUp := up.Requests()[mark:]
	mark = len(up.Requests())
	readReplies(up, r)
	cur, launch, err := startNew(ctx, newBin.Server, newDir, dsnNew, root, d)
	if err != nil {
		t.Fatal(err)
	}
	newTokens := map[string]string{local: launch}
	if m.admin != "" {
		// The new server takes no ID token: each user signs in once, as at the cutover.
		newTokens = map[string]string{}
		for _, u := range m.users {
			if newTokens[u], err = newLogin(ctx, p, cur.base, u, "User "+strings.SplitN(u, "|", 2)[0]); err != nil {
				t.Fatalf("%v\nlog:\n%s", err, tail(cur.log))
			}
		}
	}
	nc := newClient(cur.base, newTokens)
	err = r.run(ctx, nc)
	cur.stop()
	if err != nil {
		t.Fatalf("the new server reads: %v\nlog:\n%s", err, tail(cur.log))
	}
	newUp := up.Requests()[mark:]
	if m.rehearse != "" {
		m.rehearsal(ctx, oldBins.Server, newBin.Server, dir, dsnA, dsnNew, root, d, tokens[m.rehearse], newTokens[m.rehearse])
	}
	oc.tr.Upstream, nc.tr.Upstream = byLane(oldUp), byLane(newUp)
	report, ok, applied := judge(oc.tr, nc.tr)
	if keep := os.Getenv("DIFFTEST_MIGRATE_DUMP"); keep != "" {
		for side, v := range map[string]any{"old": applied[0], "new": applied[1], "old.raw": oc.tr, "new.raw": nc.tr} {
			if err := writeJSONFile(filepath.Join(keep, m.name+"-"+side+".json"), v); err != nil {
				t.Error(err)
			}
		}
	}
	if !ok {
		t.Errorf("old and new differ on the imported data:\n%s", report)
	} else {
		t.Logf("the imported data reads consistently:\n%s", report)
	}
	return &result{report: rep, oldUp: oldUp, newUp: newUp}
}

// sortUnordered puts, on one side, the lists whose order is not part of
// the contract into one order, so only their sets are compared:
//   - each tree's branches of a list response, by session id. The old list
//     returned them by session id, the new server by activity; the old frontend sorts
//     them by activity itself (useChat.ts, ChatSidebar.vue).
//   - each channel's bindings of /v1/providers, by model and override. The
//     old query has no ORDER BY (heap order, which an update moves), the new server
//     lists them in catalog order (D-reh2-2).
//   - the usage summary's rows of one total, by user and model. The old
//     query orders by total alone, the new server breaks ties by user and model; the
//     old frontend sorts by total itself (UsageStatsView.vue). The order
//     by total is still judged.
func sortUnordered(tr scenario.Transcript) {
	for _, f := range tr.HTTP {
		switch {
		case strings.HasSuffix(f.Path, "/sessions/activity"):
			acts, _ := at(f.Body, "activities").(map[string]any)
			for _, a := range acts {
				bs, _ := at(a, "branches").([]any)
				sort.SliceStable(bs, func(i, j int) bool {
					return fmt.Sprint(at(bs[i], "session_id")) < fmt.Sprint(at(bs[j], "session_id"))
				})
			}
		case strings.HasSuffix(f.Path, "/v1/providers"):
			ps, _ := f.Body.([]any)
			for _, p := range ps {
				bs, _ := at(p, "bindings").([]any)
				sort.SliceStable(bs, func(i, j int) bool { return bindingKey(bs[i]) < bindingKey(bs[j]) })
			}
		case strings.HasSuffix(f.Path, "/v1/usage/summary"):
			rows, _ := f.Body.([]any)
			for lo := 0; lo < len(rows); {
				hi := lo + 1
				for hi < len(rows) && atInt(rows[hi], "total_tokens") == atInt(rows[lo], "total_tokens") {
					hi++
				}
				tie := rows[lo:hi]
				sort.SliceStable(tie, func(i, j int) bool { return usageKey(tie[i]) < usageKey(tie[j]) })
				lo = hi
			}
		}
	}
}

func bindingKey(b any) string {
	return fmt.Sprint(at(b, "model_id")) + "\x00" + fmt.Sprint(at(b, "override_api_id"))
}

func usageKey(r any) string {
	return fmt.Sprint(at(r, "user_id")) + "\x00" + fmt.Sprint(at(r, "model"))
}

func byLane(rs []fakeup.Request) map[string][]fakeup.Request {
	out := map[string][]fakeup.Request{}
	for _, r := range rs {
		out[r.Lane] = append(out[r.Lane], r)
	}
	return out
}

// judge normalizes both transcripts and compares them with the decided
// differences of difftest set back, and those of the import.
func judge(old, new scenario.Transcript) (string, bool, [2]map[string]any) {
	sortUnordered(old)
	sortUnordered(new)
	setAside := aside(old, new)
	o, n := compare.PairTools(norm.Transcript(old), norm.Transcript(new))
	o, n, intended := compare.ApplyIntended(compare.Registry, o, n)
	o, n, known := compare.ApplyIntended(compare.KnownNew, o, n)
	o, n, imported := compare.ApplyIntended(Imported, o, n)
	diffs := append(compare.Relational(o, n), compare.StrictOffsets(new)...)
	var b strings.Builder
	for _, a := range append(append(intended, known...), imported...) {
		fmt.Fprintln(&b, a)
	}
	for _, l := range setAside {
		fmt.Fprintln(&b, l)
	}
	b.WriteString(compare.Report(diffs))
	return b.String(), len(diffs) == 0, [2]map[string]any{o, n}
}

func execAll(ctx context.Context, dsn string, stmts []string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	for _, s := range stmts {
		if _, err := conn.Exec(ctx, s); err != nil {
			return fmt.Errorf("%w\n%s", err, s)
		}
	}
	return nil
}

// copyDB copies the database of src as a template.
func copyDB(ctx context.Context, admin, src, name string) (string, func(context.Context) error, error) {
	dsn, drop, err := oldsys.CreateDB(ctx, admin, name)
	if err != nil {
		return "", nil, err
	}
	if err := drop(ctx); err != nil {
		return "", nil, err
	}
	dbName := dsn[strings.LastIndex(dsn, "/")+1:]
	if i := strings.Index(dbName, "?"); i >= 0 {
		dbName = dbName[:i]
	}
	srcName := src[strings.LastIndex(src, "/")+1:]
	if i := strings.Index(srcName, "?"); i >= 0 {
		srcName = srcName[:i]
	}
	if err := execAll(ctx, admin, []string{`CREATE DATABASE "` + dbName + `" TEMPLATE "` + srcName + `"`}); err != nil {
		return "", nil, err
	}
	return dsn, drop, nil
}
