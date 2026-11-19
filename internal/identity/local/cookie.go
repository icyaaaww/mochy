package local

import (
	"fmt"
	"net/http"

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
// Host. Any other request is ErrRejected and gets no cookie.
func (p *Provider) Grant(w http.ResponseWriter, r *http.Request) error {
	if !loopbackSource(r.RemoteAddr) || !allowedHost(r.Host) {
		return fmt.Errorf("%w: not a direct local request", identity.ErrRejected)
	}
	for _, h := range proxyHeaders {
		if r.Header.Get(h) != "" {
			return fmt.Errorf("%w: proxied request", identity.ErrRejected)
		}
	}
	http.SetCookie(w, identity.SessionCookie(CookieName, p.token.Reveal(), 0, r.TLS != nil))
	return nil
}
