// Package migrate checks the import of the old system's database into the new server:
// the old server writes the conversations, configuration and usage of two
// OIDC users (and, in a second database, of the auth-off user in the
// shapes of an older release), the new server's import-v0 copies the database, and the
// old server and the new server answer the same reads and the same continue on what
// each holds. The two transcripts must be judged consistent.
package migrate

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"
)

// clientID is the one client the issuer signs tokens for.
const clientID = "difftest-migrate"

// idp is an OpenID Connect issuer: discovery and its key, which the old
// server verifies the ID tokens a test hands its users against, and the
// code grant the new server's login exchanges (approve stands in for the user at the
// authorize page). It has no userinfo, so the new server takes the ID token's claims.
type idp struct {
	srv *httptest.Server
	key *rsa.PrivateKey

	mu    sync.Mutex
	codes map[string]string // code -> ID token
}

func newIdP() (*idp, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	p := &idp{key: key, codes: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		u := p.srv.URL
		writeJSON(w, map[string]any{"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token",
			"userinfo_endpoint": u + "/userinfo", "jwks_uri": u + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		pub := p.key.PublicKey
		writeJSON(w, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes())}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		id, ok := p.codes[r.PostForm.Get("code")]
		delete(p.codes, r.PostForm.Get("code"))
		p.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		writeJSON(w, map[string]any{"access_token": "unused", "token_type": "Bearer", "expires_in": 3600, "id_token": id})
	})
	p.srv = httptest.NewServer(mux)
	return p, nil
}

func (p *idp) URL() string { return p.srv.URL }
func (p *idp) Close()      { p.srv.Close() }

// token is an ID token of sub named name, valid for a day.
func (p *idp) token(sub, name string) (string, error) {
	now := time.Now()
	head, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{"iss": p.srv.URL, "sub": sub, "aud": clientID, "iat": now.Unix(),
		"exp": now.Add(24 * time.Hour).Unix(), "name": name, "email": sub + "@example.com", "email_verified": true})
	if err != nil {
		return "", err
	}
	signing := b64(head) + "." + b64(body)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

// approve stands in for sub, named name, signing in at the authorize URL a
// login redirected to; it returns the callback query the IdP sends back.
func (p *idp) approve(authorize, sub, name string) (url.Values, error) {
	u, err := url.Parse(authorize)
	if err != nil {
		return nil, err
	}
	id, err := p.token(sub, name)
	if err != nil {
		return nil, err
	}
	code := rand.Text()
	p.mu.Lock()
	p.codes[code] = id
	p.mu.Unlock()
	return url.Values{"code": {code}, "state": {u.Query().Get("state")}}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
