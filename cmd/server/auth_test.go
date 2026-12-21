package main

import (
	"errors"
	"io"
	"testing"

	"github.com/mochyai/mochy/internal/host/domain"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
)

// The old auth section with auth.enabled picks the OIDC identity; the
// OIDC_* variables override the file as the old loader did; the redirect
// URL defaults to server.base_url + /api/auth/callback.
func TestAuthSectionSelectsOIDC(t *testing.T) {
	file := writeFile(t, `server: {base_url: "https://api.example"}
auth:
  enabled: true
  cookie_secure: true
  provider: "https://file-idp.example"
  client_id: "web"
  client_secret: "file-secret"
  frontend_url: "https://app.example"
  scopes: [openid, offline_access]
  admin_subs: ["file-admin"]
`)
	env := map[string]string{}
	parse := func() config {
		t.Helper()
		c, err := parseConfig([]string{"--state-dir", "/s", "-conf", file}, func(k string) string { return env[k] }, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := parse()
	if c.Raw.Identity != domain.IdentityOIDC || c.OIDC == nil {
		t.Fatalf("identity %q, oidc %v; want oidc", c.Raw.Identity, c.OIDC)
	}
	o := c.OIDC
	if o.Issuer != "https://file-idp.example" || o.ClientID != "web" || o.ClientSecret.Reveal() != "file-secret" ||
		o.RedirectURL != "https://api.example/api/auth/callback" || o.FrontendURL != "https://app.example" ||
		!o.CookieSecure || len(o.Scopes) != 2 {
		t.Fatalf("oidc config %+v", o)
	}
	wantAdmins(t, c, identitydomain.SubjectRef{Issuer: "https://file-idp.example", Subject: "file-admin"})
	for _, d := range c.Disabled {
		if len(d) >= 4 && d[:4] == "auth" {
			t.Fatalf("auth reported disabled: %q", d)
		}
	}

	env = map[string]string{"OIDC_PROVIDER": "https://env-idp.example", "OIDC_CLIENT_SECRET": "env-secret",
		"OIDC_REDIRECT_URL": "https://cb.example/cb", "OIDC_FRONTEND_URL": "https://front.example",
		"OIDC_ADMIN_SUBS": " a1 , a2,,"}
	o = parse().OIDC
	if o.Issuer != "https://env-idp.example" || o.ClientSecret.Reveal() != "env-secret" || o.RedirectURL != "https://cb.example/cb" ||
		o.FrontendURL != "https://front.example" {
		t.Fatalf("env overrides: %+v", o)
	}
	wantAdmins(t, parse(), identitydomain.SubjectRef{Issuer: "https://env-idp.example", Subject: "a1"},
		identitydomain.SubjectRef{Issuer: "https://env-idp.example", Subject: "a2"})
}

func wantAdmins(t *testing.T, c config, want ...identitydomain.SubjectRef) {
	t.Helper()
	if len(c.Admins) != len(want) {
		t.Fatalf("admins %v; want %v", c.Admins, want)
	}
	for i := range want {
		if c.Admins[i] != want[i] {
			t.Fatalf("admins %v; want %v", c.Admins, want)
		}
	}
}

// Without auth.enabled the identity stays local, whatever OIDC_* says.
func TestAuthDisabledStaysLocal(t *testing.T) {
	file := writeFile(t, "auth: {enabled: false, provider: \"https://idp.example\", client_id: web}\n")
	c, err := parseConfig([]string{"--state-dir", "/s", "-conf", file},
		func(k string) string { return map[string]string{"OIDC_ADMIN_SUBS": "a1"}[k] }, io.Discard)
	if err != nil || c.Raw.Identity != "" || c.OIDC != nil || c.Admins != nil {
		t.Fatalf("identity %q, oidc %v, admins %v, err %v; want local", c.Raw.Identity, c.OIDC, c.Admins, err)
	}
	c, err = parseConfig([]string{"--state-dir", "/s"}, func(string) string { return "" }, io.Discard)
	if err != nil || c.Raw.Identity != "" || c.OIDC != nil {
		t.Fatalf("no file: identity %q, err %v", c.Raw.Identity, err)
	}
}

// auth.enabled without an issuer or a client id cannot log anyone in: the
// start is refused (exit 2) instead of serving logins that always fail.
func TestAuthEnabledNeedsIssuerAndClient(t *testing.T) {
	for name, body := range map[string]string{
		"no provider":     "auth: {enabled: true, client_id: web}\n",
		"no client id":    "auth: {enabled: true, provider: \"https://idp.example\"}\n",
		"relative issuer": "auth: {enabled: true, provider: \"/idp\", client_id: web}\n",
	} {
		file := writeFile(t, body)
		if _, err := parseConfig([]string{"--state-dir", "/s", "-conf", file}, func(string) string { return "" }, io.Discard); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Errorf("%s: err = %v; want ErrInvalidConfig", name, err)
		}
	}
}

func TestBuiltinPasswordConfig(t *testing.T) {
	c, err := parseConfig([]string{"--state-dir", "/s", "--site-url", "https://chat.example"},
		func(k string) string { return map[string]string{"MOCHY_PASSWORD": "my-secret-password"}[k] }, io.Discard)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if c.Raw.Identity != domain.IdentityBuiltin || c.Builtin == nil || c.Builtin.Password.Reveal() != "my-secret-password" || c.Builtin.SiteURL != "https://chat.example" {
		t.Fatalf("builtin config = %+v, identity = %q", c.Builtin, c.Raw.Identity)
	}

	// Blank MOCHY_PASSWORD is rejected rather than silently falling back to local.
	if _, err := parseConfig([]string{"--state-dir", "/s"},
		func(k string) string { return map[string]string{"MOCHY_PASSWORD": "   "}[k] }, io.Discard); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("blank MOCHY_PASSWORD err = %v, want ErrInvalidConfig", err)
	}

	// Both OIDC and MOCHY_PASSWORD configured is rejected explicitly, even if OIDC fields are incomplete.
	oidcFile := writeFile(t, `auth: {enabled: true}`)
	if _, err := parseConfig([]string{"--state-dir", "/s", "-conf", oidcFile},
		func(k string) string { return map[string]string{"MOCHY_PASSWORD": "my-secret-password"}[k] }, io.Discard); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("OIDC + MOCHY_PASSWORD err = %v, want ErrInvalidConfig", err)
	}

	// Putting MOCHY_PASSWORD in the YAML file's env block is rejected so secrets stay in process env only.
	envFile := writeFile(t, "env:\n  MOCHY_PASSWORD: file-password\n")
	if _, err := parseConfig([]string{"--state-dir", "/s", "-conf", envFile},
		func(string) string { return "" }, io.Discard); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("file env MOCHY_PASSWORD err = %v, want ErrInvalidConfig", err)
	}
}
