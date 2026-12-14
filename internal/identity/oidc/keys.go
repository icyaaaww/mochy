package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

// fetchTimeout bounds one call to the IdP made during a login.
const fetchTimeout = 10 * time.Second

// metadata is the part of the discovery document the provider uses, and
// the client config over it.
type metadata struct {
	Issuer      string `json:"issuer"`
	AuthURL     string `json:"authorization_endpoint"`
	TokenURL    string `json:"token_endpoint"`
	UserInfoURL string `json:"userinfo_endpoint"`
	JWKSURL     string `json:"jwks_uri"`
	client      *oauth2.Config
	clientOnce  sync.Once
}

// oauth is one client config per discovery, so the auth style oauth2
// detects at the first exchange is kept.
func (m *metadata) oauth(cfg Config) *oauth2.Config {
	m.clientOnce.Do(func() {
		m.client = &oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret.Reveal(),
			RedirectURL: cfg.RedirectURL, Scopes: cfg.Scopes,
			Endpoint: oauth2.Endpoint{AuthURL: m.AuthURL, TokenURL: m.TokenURL}}
	})
	return m.client
}

// issuer reads the IdP's discovery document, kept once it has been read,
// and its signing keys, read afresh for each login's ID token.
type issuer struct {
	url        string
	sameOrigin bool
	http       *http.Client
	log        *slog.Logger

	mu sync.Mutex
	md *metadata
}

// metadata returns the discovery document. An unreachable IdP, or one
// whose document names another issuer, is undetermined.
func (is *issuer) metadata(ctx context.Context) (*metadata, error) {
	is.mu.Lock()
	md := is.md
	is.mu.Unlock()
	if md != nil {
		return md, nil
	}
	md = &metadata{}
	if err := is.getJSON(ctx, strings.TrimSuffix(is.url, "/")+"/.well-known/openid-configuration", md); err != nil {
		is.log.WarnContext(ctx, "oidc: issuer unreachable", "issuer", is.url, "err", err)
		return nil, undetermined("discovery", err)
	}
	if md.Issuer != is.url {
		err := fmt.Errorf("issuer %q, configured %q", md.Issuer, is.url)
		is.log.WarnContext(ctx, "oidc: discovery names another issuer", "err", err)
		return nil, undetermined("discovery", err)
	}
	if is.sameOrigin && !md.localEndpoints() {
		return nil, undetermined("discovery", errors.New("issuer endpoint has a different origin"))
	}
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.md == nil {
		is.md = md
	}
	return is.md, nil
}

// keys returns the signing keys of kid (every one when kid is empty). A
// kid the IdP does not publish is rejected; an unreachable IdP is
// undetermined.
func (is *issuer) keys(ctx context.Context, kid string) ([]jose.JSONWebKey, error) {
	md, err := is.metadata(ctx)
	if err != nil {
		return nil, err
	}
	var set jose.JSONWebKeySet
	if err := is.getJSON(ctx, md.JWKSURL, &set); err != nil {
		is.log.WarnContext(ctx, "oidc: key set unreachable", "issuer", is.url, "err", err)
		return nil, undetermined("key set", err)
	}
	var out []jose.JSONWebKey
	for _, k := range set.Keys {
		if (k.Use == "" || k.Use == "sig") && (kid == "" || k.KeyID == kid) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil, rejected("unknown signing key")
	}
	return out, nil
}

func (is *issuer) getJSON(ctx context.Context, url string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := is.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}
