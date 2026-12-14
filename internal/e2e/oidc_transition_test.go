//go:build e2e

package e2e

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity/oidc/oidctest"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Use the same deployment store and state directory through enable and rollback.
func TestOIDCAlternateLogin(t *testing.T) {
	primary := oidctest.New(t, time.Now)
	alt := primary.Alias()
	dsn, dir := sqliteEngine.dsn(t), t.TempDir()
	start := func(name string, other *oidctest.IdP) *proc {
		t.Helper()
		cfg := "server:\n  base_url: https://app.example\nmachines:\n  enabled: true\nauth:\n  enabled: true\n  provider: " + primary.URL() + "\n  client_id: " + oidctest.ClientID + "\n  frontend_url: https://app.example\n  admin_subs: [admin]\n"
		if other != nil {
			cfg += "  same_instance_alternate_issuer: " + other.URL() + "\n"
		}
		path := filepath.Join(dir, name+".yaml")
		if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		return startServer(t, name, dsn, filepath.Join(dir, "state"), "-conf", path)
	}
	old := start("single", nil)
	const path = "/api/auth/alternate/login"
	if got := get(t, old.base+path, nil).StatusCode; got != 404 {
		t.Fatalf("default alternate = %d", got)
	}
	primary.SetUser("member", oidctest.User{Name: "Original", Email: "same@example.org"})
	previous := browserSignIn(t, old, primary, false, false, "member", 302)
	up := fakeoai.New(t, fakeoai.Reply{Content: []string{"preserved"}})
	adm := previous.newTree(previous.configure(up), "hello")
	previous.follow(adm, "").toEnd(t)
	file := upload(t, previous, "sample.txt", "fixture")
	device := pairComputer(t, &proc{client: previous}).id
	old.terminate()

	dual := start("parallel", alt)
	address := dual.addr()
	alternate := func(sub string, want int) *client {
		t.Helper()
		return browserSignIn(t, dual, alt, true, true, sub, want)
	}
	check := func(c *client, admin bool) {
		t.Helper()
		var info struct {
			Sub, Name string
			Admin     bool `json:"is_admin"`
		}
		c.call(http.MethodGet, "/api/auth/userinfo", nil, 200, &info)
		if info.Admin != admin {
			t.Fatal("admin rule changed")
		}
		if admin {
			if info.Sub != "admin" {
				t.Fatal("wrong admin")
			}
			if code, _ := c.do(http.MethodGet, "/api/branches/"+adm.Branch+"/history", nil); code != 404 {
				t.Fatalf("foreign history = %d", code)
			}
			return
		}
		if info.Sub != "member" || info.Name != "Original" {
			t.Fatal("account changed")
		}
		history := c.history(adm.Branch)
		if len(history) == 0 || history[len(history)-1].text() != "preserved" {
			t.Fatal("history missing")
		}
		var listed struct {
			Machines []struct{ ID string } `json:"machines"`
		}
		c.call(http.MethodGet, "/api/v1/machines", nil, 200, &listed)
		if len(listed.Machines) != 1 || listed.Machines[0].ID != device {
			t.Fatal("paired device changed")
		}
		checkFixtureDownload(t, c, file, "fixture")
	}
	check(newClient(t, address, previous.token), false)
	check(browserSignIn(t, dual, primary, true, false, "member", 302), false)
	alt.SetUser("member", oidctest.User{Name: "Other", Email: "different@example.org"})
	viaAlt := alternate("member", 302)
	check(viaAlt, false)
	alt.SetUser("admin", oidctest.User{Email: "same@example.org"})
	alternate("admin", 401) // No binding, even with a matching email and an allowlisted subject.
	check(signedIn(t, primary, address, "admin"), true)
	check(alternate("admin", 302), true)
	dual.terminate()

	back := start("rollback", nil)
	if got := get(t, back.base+path, nil).StatusCode; got != 404 {
		t.Fatalf("disabled alternate = %d", got)
	}
	check(newClient(t, back.addr(), viaAlt.token), false)
	check(newClient(t, back.addr(), previous.token), false)
	check(browserSignIn(t, back, primary, false, false, "member", 302), false)
}

// Follow the actual links offered to a signed-out browser. The tab-local
// parameters of the device link never enter the IdP request.
func browserSignIn(t *testing.T, p *proc, idp *oidctest.IdP, enabled, alternate bool, sub string, want int) *client {
	t.Helper()
	const target = "https://app.example/chat/settings/devices#login-1234"
	path := "/api/auth/login?choose=1&return_to=" + url.QueryEscape(target)
	callback := "/api/auth/callback"
	if enabled {
		resp, err := noRedirect.Get(p.base + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || len(resp.Cookies()) != 0 {
			t.Fatal("expected a choice before any login state")
		}
		login := "/api/auth/login"
		if alternate {
			login, callback = "/api/auth/alternate/login", "/api/auth/alternate/callback"
		}
		_, tail, found := strings.Cut(string(body), `href="`+login+"?")
		query, _, closed := strings.Cut(tail, `"`)
		if !found || !closed {
			t.Fatal("login option missing")
		}
		path = login + "?" + html.UnescapeString(query)
	}
	l := get(t, p.base+path, nil)
	loc := l.Header.Get("Location")
	if l.StatusCode != 302 || !strings.HasPrefix(loc, idp.URL()+"/") || strings.Contains(loc, "login-1234") {
		t.Fatal("unexpected authorization redirect")
	}
	b, err := url.Parse(idp.Approve(loc, sub))
	if err != nil || b.Path != callback || b.Scheme != "https" || b.Host != "app.example" {
		t.Fatal("wrong callback")
	}
	cb := get(t, p.base+b.RequestURI(), l.Cookies())
	if cb.StatusCode != want {
		t.Fatalf("callback = %d, want %d", cb.StatusCode, want)
	}
	for _, cookie := range cb.Cookies() {
		if cookie.Name == "mochy_session" && cookie.MaxAge > 0 {
			if want != 302 || cb.Header.Get("Location") != target || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
				t.Fatal("unexpected session or return target")
			}
			return newClient(t, p.addr(), cookie.Value)
		}
	}
	if want == 302 {
		t.Fatal("missing session")
	}
	return nil
}

func checkFixtureDownload(t *testing.T, c *client, key, want string) {
	t.Helper()
	var signed struct{ URL string }
	c.call(http.MethodGet, "/api/v1/files/download-url?s3_key="+url.QueryEscape(key), nil, 200, &signed)
	if !strings.HasPrefix(signed.URL, "/api/blob/") {
		t.Fatal("expected a local signed blob path")
	}
	resp, err := noRedirect.Get(c.base + signed.URL)
	if err != nil {
		t.Fatal("signed GET failed")
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(got) != want {
		t.Fatal("fixture bytes changed")
	}
}
