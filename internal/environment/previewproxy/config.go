// Package previewproxy serves user-accessible web previews on strictly
// isolated origins (distinct eTLD+1 in hosted deployments, <id>.localhost:<port>
// on loopback Single/Desktop), blocking Service Workers, CSWSH/CSRF, and
// credential/cookie leakage.
package previewproxy

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"

	"golang.org/x/net/publicsuffix"
)

const (
	// ModeDisabled indicates no isolated preview origin is available.
	ModeDisabled = "disabled"
	// ModeIsolatedProxy indicates previews run on an isolated origin proxy.
	ModeIsolatedProxy = "isolated_proxy"

	// AuthPath is the reserved platform route that exchanges a single-use
	// preview ticket for a host-only preview cookie.
	AuthPath = "/_mochy_preview_auth"
)

var (
	// ErrInvalidPreviewDomain reports a malformed preview domain configuration.
	ErrInvalidPreviewDomain = errors.New("previewproxy: invalid preview domain")
	// ErrSameOriginPreviewDomain reports that the configured preview domain
	// shares a registrable domain (eTLD+1) with the main site URL.
	ErrSameOriginPreviewDomain = errors.New("previewproxy: preview domain must use a different registrable domain (eTLD+1) than the main site")
)

// OriginConfig describes how preview origins are formed and matched.
type OriginConfig struct {
	// PreviewDomain is the dedicated registrable domain (e.g. "mochy-preview.example")
	// used for hosted previews (<id>.<PreviewDomain>). Empty for loopback mode.
	PreviewDomain string
	// SiteURLs are the main site URLs (--site-url, --base-url) whose eTLD+1
	// must be strictly distinct from PreviewDomain in hosted mode.
	SiteURLs []string
	// LoopbackOnly allows <id>.localhost:<ListenPort> when PreviewDomain is empty.
	LoopbackOnly bool
	// ListenPort is the HTTP port used in loopback <id>.localhost:<port> mode.
	ListenPort uint16
	// InsecureHosted uses http:// instead of https:// for PreviewDomain (tests only).
	InsecureHosted bool
}

// OriginResolver validates and constructs isolated preview origins and parses
// incoming Host headers.
type OriginResolver struct {
	previewDomain string // lowercase without leading/trailing dot; empty in loopback mode
	loopbackOnly  bool
	loopbackPort  atomic.Uint32
	https         bool
}

// NewOriginResolver validates cfg and returns an OriginResolver.
// If PreviewDomain is set, it verifies strict eTLD+1 separation against every
// URL in SiteURLs using golang.org/x/net/publicsuffix. If PreviewDomain is
// empty and LoopbackOnly is true, loopback <id>.localhost:<port> mode activates
// once a non-zero ListenPort is configured (either here or via SetListenPort).
// Otherwise previews are disabled (fail closed).
func NewOriginResolver(cfg OriginConfig) (*OriginResolver, error) {
	dom := strings.ToLower(strings.TrimSpace(cfg.PreviewDomain))
	if dom != "" {
		if err := ValidateDomainSeparation(dom, cfg.SiteURLs...); err != nil {
			return nil, err
		}
		return &OriginResolver{
			previewDomain: dom,
			https:         !cfg.InsecureHosted,
		}, nil
	}
	r := &OriginResolver{
		loopbackOnly: cfg.LoopbackOnly,
		https:        false,
	}
	if cfg.LoopbackOnly && cfg.ListenPort > 0 {
		r.loopbackPort.Store(uint32(cfg.ListenPort))
	}
	return r, nil
}

// SetListenPort updates the bound HTTP port used for loopback
// <id>.localhost:<port> origins (for listeners bound with port :0).
func (r *OriginResolver) SetListenPort(port uint16) {
	if r == nil || !r.loopbackOnly || r.previewDomain != "" || port == 0 {
		return
	}
	r.loopbackPort.Store(uint32(port))
}

// Mode returns ModeIsolatedProxy or ModeDisabled.
func (r *OriginResolver) Mode() string {
	if r.Enabled() {
		return ModeIsolatedProxy
	}
	return ModeDisabled
}

// Enabled reports whether previews are enabled.
func (r *OriginResolver) Enabled() bool {
	if r == nil {
		return false
	}
	if r.previewDomain != "" {
		return true
	}
	return r.loopbackOnly && r.loopbackPort.Load() > 0
}

// SecureCookie reports whether preview cookies must use __Host- + Secure.
func (r *OriginResolver) SecureCookie() bool { return r.https }

// OriginFor returns the full preview origin URL (e.g. "https://<id>.<domain>"
// or "http://<id>.localhost:<port>") for previewID.
func (r *OriginResolver) OriginFor(previewID string) (string, error) {
	if !r.Enabled() {
		return "", ErrInvalidPreviewDomain
	}
	if !validLabel(previewID) {
		return "", fmt.Errorf("%w: invalid preview id %q", ErrInvalidPreviewDomain, previewID)
	}
	if r.previewDomain != "" {
		scheme := "https"
		if !r.https {
			scheme = "http"
		}
		return fmt.Sprintf("%s://%s.%s", scheme, previewID, r.previewDomain), nil
	}
	return fmt.Sprintf("http://%s.localhost:%d", previewID, r.loopbackPort.Load()), nil
}

// ParseHost classifies an incoming HTTP Host header:
//   - isPreviewHost: true whenever the host belongs to the preview namespace
//     (so unknown subdomains return 404 on previewproxy and NEVER fall back to
//     the main app).
//   - previewID: the single DNS label before the preview suffix when valid,
//     else "".
func (r *OriginResolver) ParseHost(hostHeader string) (previewID string, isPreviewHost bool) {
	if !r.Enabled() {
		return "", false
	}
	host := strings.TrimSuffix(stripPort(strings.ToLower(strings.TrimSpace(hostHeader))), ".")
	if host == "" {
		return "", false
	}
	if r.previewDomain != "" {
		if host == r.previewDomain {
			return "", true
		}
		suffix := "." + r.previewDomain
		if !strings.HasSuffix(host, suffix) {
			return "", false
		}
		sub := strings.TrimSuffix(host, suffix)
		if validLabel(sub) {
			return sub, true
		}
		return "", true
	}
	// Loopback mode: <preview_id>.localhost (never bare "localhost" which is the main app).
	const localSuffix = ".localhost"
	if !strings.HasSuffix(host, localSuffix) {
		return "", false
	}
	sub := strings.TrimSuffix(host, localSuffix)
	if validLabel(sub) {
		return sub, true
	}
	return "", true
}

// ExpectedOrigin returns the canonical Origin header value expected for
// requests targeting hostHeader.
func (r *OriginResolver) ExpectedOrigin(hostHeader string) string {
	scheme := "http"
	if r.https {
		scheme = "https"
	}
	return scheme + "://" + strings.ToLower(strings.TrimSpace(hostHeader))
}

// ValidateDomainSeparation verifies that previewDomain is a valid non-IP DNS
// domain and has a strictly different registrable domain (eTLD+1) from every
// non-empty siteURL.
func ValidateDomainSeparation(previewDomain string, siteURLs ...string) error {
	dom := strings.ToLower(strings.TrimSpace(previewDomain))
	if dom == "" || strings.Contains(dom, "://") || strings.ContainsAny(dom, "/:\\ \t\r\n") ||
		strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") {
		return fmt.Errorf("%w: %q", ErrInvalidPreviewDomain, previewDomain)
	}
	if _, err := netip.ParseAddr(dom); err == nil {
		return fmt.Errorf("%w: IP literals are not allowed (%q)", ErrInvalidPreviewDomain, previewDomain)
	}
	if dom == "localhost" || strings.HasSuffix(dom, ".localhost") {
		return fmt.Errorf("%w: localhost is reserved for loopback mode", ErrInvalidPreviewDomain)
	}
	previewETLD, err := publicsuffix.EffectiveTLDPlusOne(dom)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrInvalidPreviewDomain, previewDomain, err)
	}

	for _, raw := range siteURLs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		siteHost := extractHost(raw)
		if siteHost == "" {
			continue
		}
		if _, err := netip.ParseAddr(siteHost); err == nil {
			continue
		}
		if siteHost == dom || strings.HasSuffix(siteHost, "."+dom) || strings.HasSuffix(dom, "."+siteHost) {
			return fmt.Errorf("%w: preview %q overlaps site %q", ErrSameOriginPreviewDomain, dom, siteHost)
		}
		siteETLD, err := publicsuffix.EffectiveTLDPlusOne(siteHost)
		if err != nil {
			continue
		}
		if strings.EqualFold(previewETLD, siteETLD) {
			return fmt.Errorf("%w: preview %q and site %q share eTLD+1 %q", ErrSameOriginPreviewDomain, dom, siteHost, previewETLD)
		}
	}
	return nil
}

func extractHost(rawURL string) string {
	s := rawURL
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(stripPort(u.Host))
}

func stripPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func validLabel(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (c == '-' && i > 0 && i < len(s)-1)) {
			return false
		}
	}
	return true
}
