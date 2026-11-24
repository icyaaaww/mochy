package local

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/identity"
)

// CookieName is the cookie Grant sets. Only this name is read.
const CookieName = "mochy_launch"

// proxyHeaders mark a request forwarded by a reverse proxy: a proxy on
// this host makes remote requests arrive from loopback, so such a request
// is never granted the cookie.
var proxyHeaders = []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "Cf-Connecting-Ip"}

var _ identity.BrowserGrant = (*Provider)(nil)

// Grant sets the launch cookie (HttpOnly, SameSite=Strict, Path=/, ending
// with the browser session) for a direct loopback request with an allowed
// Host. Any other request is ErrRejected and gets no cookie. Under
// RequireTickets the request also has to carry an unused ticket; one that
// already holds the cookie, a reload or the launch redirect, passes without
// a new one when no other origin started it.
func (p *Provider) Grant(w http.ResponseWriter, r *http.Request) error {
	if !loopbackSource(r.RemoteAddr) || !allowedHost(r.Host) {
		return fmt.Errorf("%w: not a direct local request", identity.ErrRejected)
	}
	for _, h := range proxyHeaders {
		if r.Header.Get(h) != "" {
			return fmt.Errorf("%w: proxied request", identity.ErrRejected)
		}
	}
	if p.requireTicket && !p.take(r.URL.Query().Get(TicketParam)) {
		if c, err := r.Cookie(CookieName); err != nil || !p.matches(c.Value) || !ownNavigation(r) {
			return fmt.Errorf("%w: no launch ticket", identity.ErrRejected)
		}
		return nil
	}
	http.SetCookie(w, identity.SessionCookie(CookieName, p.token.Reveal(), 0, r.TLS != nil))
	return nil
}

// ownNavigation reports whether no other origin started a page load: the
// app or the person did (Sec-Fetch-Site none, which a navigation keeps
// through the launch redirect), this origin's own page did, or the browser
// sends no fetch metadata, and any Origin header present matches this
// request's own scheme and Host. It is not identity.SameOrigin, which
// refuses none for API requests. Another port on this host is the same
// site, so SameSite=Strict alone would let its pages load this one with
// the cookie.
func ownNavigation(r *http.Request) bool {
	if s, ok := r.Header["Sec-Fetch-Site"]; ok && (len(s) != 1 || s[0] != "none" && s[0] != "same-origin") {
		return false
	}
	o, ok := r.Header["Origin"]
	if !ok {
		return true
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return len(o) == 1 && strings.EqualFold(o[0], scheme+"://"+r.Host)
}
