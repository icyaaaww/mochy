package identity

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Credential is the one rule for where a request's credential is: the
// Authorization header when present, a bearer or nothing; otherwise the
// cookie named cookie, and only on a same-origin request, so a page of
// another origin cannot ride on it under the allow-all CORS. site is the
// deployment's public origin (scheme://host) when a proxy may stand in
// front of it, "" otherwise. Every error is ErrRejected.
func Credential(r *http.Request, cookie, site string) (string, error) {
	if h := r.Header.Values("Authorization"); len(h) > 0 {
		scheme, tok, ok := strings.Cut(h[0], " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || tok == "" {
			return "", fmt.Errorf("%w: malformed bearer", ErrRejected)
		}
		return tok, nil
	}
	c, err := r.Cookie(cookie)
	if err != nil || c.Value == "" {
		return "", fmt.Errorf("%w: missing bearer", ErrRejected)
	}
	if !SameOrigin(r, site) {
		return "", fmt.Errorf("%w: session cookie on a cross-origin request", ErrRejected)
	}
	return c.Value, nil
}

// SameOrigin reports whether r comes from the deployment's own pages:
// Sec-Fetch-Site, when sent, is same-origin, and Origin, when sent, is the
// request's own scheme and Host or site (or https://Host behind a plain-HTTP
// TLS-terminating proxy when Sec-Fetch-Site confirms same-origin and no site
// is configured). A request with neither header counts as same-origin: a
// same-origin GET may omit Origin and older iOS Safari sends no Sec-Fetch-Site,
// while the SameSite=Strict cookie already keeps cross-site requests from
// carrying the credential. A WebSocket handshake is checked the same way.
func SameOrigin(r *http.Request, site string) bool {
	s, hasSecFetch := r.Header["Sec-Fetch-Site"]
	if hasSecFetch && (len(s) != 1 || s[0] != "same-origin") {
		return false
	}
	o, ok := r.Header["Origin"]
	if !ok {
		return true
	}
	if len(o) != 1 {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if strings.EqualFold(o[0], scheme+"://"+r.Host) || site != "" && strings.EqualFold(o[0], site) {
		return true
	}
	return site == "" && r.TLS == nil && hasSecFetch && strings.EqualFold(o[0], "https://"+r.Host)
}

// SiteOrigin is the scheme://host of a configured public URL, "" when it
// has none.
func SiteOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// SessionCookie is a browser credential cookie as every provider writes
// it: HttpOnly, SameSite=Strict, Path=/. maxAge 0 lasts the browser
// session; below 0 deletes it.
func SessionCookie(name, value string, maxAge int, secure bool) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: secure}
}
