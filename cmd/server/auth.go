package main

import (
	"fmt"
	"strings"

	"github.com/mochyai/mochy/internal/host/domain"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/identity/oidc"
	"github.com/mochyai/mochy/internal/kernel"
)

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

	SameInstanceAlternateIssuer string `yaml:"same_instance_alternate_issuer"`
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
		SameInstanceAlternateIssuer: a.SameInstanceAlternateIssuer,
		RedirectURL:                 redirect, FrontendURL: a.FrontendURL, Scopes: a.Scopes, CookieSecure: a.CookieSecure}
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
