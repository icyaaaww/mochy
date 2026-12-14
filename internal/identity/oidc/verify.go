package oidc

import (
	"context"
	"slices"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// asymmetric are the algorithms a token may be parsed with: a
// shared-secret or unsigned token never parses, and a header naming
// another algorithm than its key's fails verification.
var asymmetric = []jose.SignatureAlgorithm{jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512, jose.EdDSA}

// profile is the OIDC profile of the ID token and of userinfo.
type profile struct {
	Sub               string `json:"sub"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
	Picture           string `json:"picture"`
}

// displayName falls back Name, PreferredUsername, Email; empty leaves the
// subject to identity's own fallback.
func (p profile) displayName() string {
	for _, s := range []string{p.Name, p.PreferredUsername, p.Email} {
		if s != "" {
			return s
		}
	}
	return ""
}

// claims are an ID token's: the registered ones and the profile, decoded
// apart because both name "sub".
type claims struct {
	std jwt.Claims
	profile
}

// verify checks the callback's ID token: its signature against the
// issuer's keys, and its iss, aud (the client id), exp and sub.
func (p *Provider) verify(ctx context.Context, raw string) (claims, error) {
	tok, err := jwt.ParseSigned(raw, asymmetric)
	if err != nil || len(tok.Headers) != 1 {
		return claims{}, rejected("not a signed JWT")
	}
	h := tok.Headers[0]
	keys, err := p.issuer.keys(ctx, h.KeyID)
	if err != nil {
		return claims{}, err
	}
	var c claims
	verified := false
	for _, k := range keys {
		if tok.Claims(k.Key, &c.std, &c.profile) == nil {
			verified = true
			break
		}
	}
	now := p.clock.Now()
	switch {
	case !verified:
		return claims{}, rejected("signature")
	case c.std.Issuer != p.issuer.url:
		return claims{}, rejected("issuer")
	case !slices.Contains(c.std.Audience, p.cfg.ClientID):
		return claims{}, rejected("audience")
	case c.std.Expiry == nil || now.After(c.std.Expiry.Time()):
		return claims{}, rejected("expired")
	case c.std.Subject == "":
		return claims{}, rejected("no subject")
	}
	// The alternate host must prove possession of a signing key trusted by
	// the primary as well. The signed issuer above is still the alternate.
	if p.primary != nil {
		trusted, err := p.primary.keys(ctx, h.KeyID)
		if err != nil {
			return claims{}, err
		}
		if !slices.ContainsFunc(trusted, func(k jose.JSONWebKey) bool {
			return tok.Claims(k.Key, &jwt.Claims{}) == nil
		}) {
			return claims{}, rejected("different signing authority")
		}
	}
	c.Sub = c.std.Subject
	return c, nil
}
