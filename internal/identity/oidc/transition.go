package oidc

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/identity"
)

const callbackPath = "/api/auth/callback"
const alternateCallback = "/api/auth/alternate/callback"

func trustedURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return nil, false
	}
	return u, u.Scheme == "https" || (u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())
}

func checkTransition(cfg Config) error {
	primary, ok := trustedURL(cfg.Issuer)
	alt, otherOK := trustedURL(cfg.SameInstanceAlternateIssuer)
	callback, callbackOK := trustedURL(cfg.RedirectURL)
	if !ok || !otherOK || strings.EqualFold(primary.Host, alt.Host) || !callbackOK || callback.EscapedPath() != callbackPath {
		return fmt.Errorf("%w: alternate login requires distinct secure issuer origins and the standard callback", ErrConfig)
	}
	return nil
}

func (md *metadata) localEndpoints() bool {
	issuer, ok := trustedURL(md.Issuer)
	if !ok {
		return false
	}
	endpoints := []string{md.AuthURL, md.TokenURL, md.JWKSURL}
	if md.UserInfoURL != "" {
		endpoints = append(endpoints, md.UserInfoURL)
	}
	for _, endpoint := range endpoints {
		u, ok := trustedURL(endpoint)
		if !ok || u.Scheme != issuer.Scheme || !strings.EqualFold(u.Host, issuer.Host) {
			return false
		}
	}
	return true
}

// Each route owns its discovery, OAuth client and verification source.
func (p *Provider) alternate() *Provider {
	alt := *p
	alt.cfg.RedirectURL = strings.TrimSuffix(p.cfg.RedirectURL, callbackPath) + alternateCallback
	alt.primary = p.issuer
	alt.issuer = &issuer{url: p.cfg.SameInstanceAlternateIssuer, http: p.http, log: p.log, sameOrigin: true}
	return &alt
}

// Bind the stored one-time verifier to this flow without changing the schema.
func (p *Provider) stateKey(state string) string {
	if p.primary == nil {
		return state
	}
	return strings.Join([]string{p.cfg.Issuer, p.issuer.url, p.cfg.ClientID, p.cfg.RedirectURL, state}, "\x00")
}

func (p *Provider) startSession(ctx context.Context, ext identity.External) (string, time.Time, error) {
	if p.cfg.SameInstanceAlternateIssuer == "" {
		return p.sessions.Start(ctx, ext)
	}
	return p.sessions.StartTransition(ctx, ext, p.cfg.Issuer, p.cfg.SameInstanceAlternateIssuer)
}
