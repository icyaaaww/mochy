package main

import (
	"fmt"
	"strings"

	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity/builtin"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/identity/oidc"
	"github.com/mochyai/mochy/internal/kernel"
)

// PasswordEnv configures the single-password builtin identity provider.
// Read from the environment only so secrets never appear in process argv.
const PasswordEnv = "MOCHY_PASSWORD"

// authSection is the old auth block (internal/conf/conf.go Auth).
type authSection struct {
	Enabled      bool     `yaml:"enabled"`
	CookieSecure bool     `yaml:"cookie_secure"`
	Provider     string   `yaml:"provider"`
	ClientID     string   `yaml:"client_id"`
	ClientSecret string   `yaml:"client_secret"`
	RedirectURL  string   `yaml:"redirect_url"`
	FrontendURL  string   `yaml:"frontend_url"`
	Scopes       []string `yaml:"scopes"`
	AdminSubs    []string `yaml:"admin_subs"`
}

// applyAuth applies the old OIDC_* overrides to the auth block.
func applyAuth(a *authSection, getenv func(string) string) {
	for k, dst := range map[string]*string{"OIDC_CLIENT_SECRET": &a.ClientSecret, "OIDC_PROVIDER": &a.Provider,
		"OIDC_REDIRECT_URL": &a.RedirectURL, "OIDC_FRONTEND_URL": &a.FrontendURL} {
		if v := getenv(k); v != "" {
			*dst = v
		}
	}
	if v := getenv("OIDC_ADMIN_SUBS"); v != "" {
		a.AdminSubs = trimAll(strings.Split(v, ","))
	}
}

// oidcConfig is the OIDC provider's config and the admin allowlist of an
// enabled auth block; the redirect URL defaults to the resolved public
// backend address + /api/auth/callback. A block oidc.New refuses is an
// invalid config.
func oidcConfig(f *deployFile) (*oidc.Config, []identitydomain.SubjectRef, error) {
	a := f.Auth
	redirect := a.RedirectURL
	if redirect == "" {
		redirect = f.Server.BaseURL + "/api/auth/callback"
	}
	cfg := &oidc.Config{Issuer: a.Provider, ClientID: a.ClientID, ClientSecret: kernel.NewSecret(a.ClientSecret),
		RedirectURL: redirect, FrontendURL: a.FrontendURL, Scopes: a.Scopes, CookieSecure: a.CookieSecure}
	if err := oidc.Check(*cfg); err != nil {
		return nil, nil, fmt.Errorf("%w: auth: %w", domain.ErrInvalidConfig, err)
	}
	var admins []identitydomain.SubjectRef
	for _, sub := range a.AdminSubs {
		if sub != "" {
			admins = append(admins, identitydomain.SubjectRef{Issuer: identitydomain.IssuerID(a.Provider), Subject: sub})
		}
	}
	return cfg, admins, nil
}

// builtinConfig resolves MOCHY_PASSWORD from the process environment when set,
// refusing config-file env values, blank passwords, or configuring both OIDC
// (auth.enabled) and MOCHY_PASSWORD simultaneously.
func builtinConfig(f *deployFile, siteURL string, procEnv func(string) string) (*builtin.Config, error) {
	if f != nil && f.Env[PasswordEnv] != "" {
		return nil, fmt.Errorf("%w: %s must be set in the process environment, not the config file's env section", domain.ErrInvalidConfig, PasswordEnv)
	}
	raw := procEnv(PasswordEnv)
	if raw == "" {
		return nil, nil
	}
	if f != nil && f.Auth.Enabled {
		return nil, fmt.Errorf("%w: auth.enabled and %s cannot both be set", domain.ErrInvalidConfig, PasswordEnv)
	}
	cfg := &builtin.Config{
		Password:     kernel.NewSecret(raw),
		SiteURL:      siteURL,
		CookieSecure: f != nil && f.Auth.CookieSecure,
	}
	if err := builtin.Check(*cfg); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", domain.ErrInvalidConfig, PasswordEnv, err)
	}
	return cfg, nil
}
