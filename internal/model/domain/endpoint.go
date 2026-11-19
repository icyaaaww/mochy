package domain

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// EndpointMode is how a channel sends one format's requests (main #157).
type EndpointMode string

const (
	// EndpointBase replaces the channel's base URL; the SDK still appends
	// the format's path.
	EndpointBase EndpointMode = "base"
	// EndpointFull is the request address itself, with {model} and, for
	// Gemini, {method} filled from the request the SDK built.
	EndpointFull EndpointMode = "full"
)

// The placeholders of a full endpoint.
const (
	PlaceholderModel  = "{model}"
	PlaceholderMethod = "{method}"
)

// Endpoint is where a channel sends one format instead of its base URL
// plus the format's SDK path. URL is kept as written.
type Endpoint struct {
	Mode EndpointMode
	URL  string
}

// Endpoints maps a format to its endpoint; a format without one follows
// the base URL.
type Endpoints map[Format]Endpoint

func (e Endpoints) clone() Endpoints { return maps.Clone(e) }

// validate checks every endpoint against the channel's formats (old
// ValidateEndpoints); the first failure wraps ErrInvalidEndpoints.
func (e Endpoints) validate(formats []Format) error {
	for _, f := range slices.Sorted(maps.Keys(e)) {
		if _, err := ParseStoredFormat(string(f)); err != nil {
			return fmt.Errorf("%w: unknown request format %q", ErrInvalidEndpoints, f)
		}
		if !slices.Contains(formats, f) {
			return fmt.Errorf("%w: format %q is not one of the channel's formats", ErrInvalidEndpoints, f)
		}
		if err := e[f].validate(f); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrInvalidEndpoints, f, err)
		}
	}
	return nil
}

func (e Endpoint) validate(f Format) error {
	if e.URL == "" || strings.TrimSpace(e.URL) != e.URL {
		return errors.New("url must be set, without surrounding spaces")
	}
	model, method := strings.Contains(e.URL, PlaceholderModel), strings.Contains(e.URL, PlaceholderMethod)
	switch e.Mode {
	case EndpointBase:
		if model || method {
			return errors.New("a base URL takes no placeholders")
		}
		_, err := ParseBaseURL(e.URL)
		return err
	case EndpointFull:
		if f == FormatGoogle && (!model || !method) {
			return errors.New("a Gemini endpoint must contain {model} and {method}: plain and streaming requests differ")
		}
		if f != FormatGoogle && method {
			return errors.New("{method} is only for Gemini")
		}
	default:
		return fmt.Errorf("mode must be %q or %q", EndpointBase, EndpointFull)
	}
	// Parsed as written too, which rejects a placeholder in the host.
	if _, err := url.Parse(e.URL); err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	return checkFullURL(strings.NewReplacer(PlaceholderModel, "m", PlaceholderMethod, "generateContent").Replace(e.URL))
}

// checkFullURL is ParseBaseURL's rule for a full address, which may carry
// a query: absolute http(s), a host, no userinfo, no link-local IP.
func checkFullURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme %q: only http and https are allowed", u.Scheme)
	}
	if u.Hostname() == "" || u.User != nil {
		return errors.New("URL must include a hostname and no user info")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		if ip = ip.Unmap(); ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return fmt.Errorf("link-local address %s is not allowed (cloud instance metadata lives there)", ip)
		}
	}
	return nil
}

// prune drops the endpoints of formats not in formats.
func (e Endpoints) prune(formats []Format) Endpoints {
	out := Endpoints{}
	for f, ep := range e {
		if slices.Contains(formats, f) {
			out[f] = ep
		}
	}
	return out
}

// Bound is what c's requests must stay within when a user's computer or
// browser sends them: the base URL, or a full endpoint cut before its
// query and at the last slash before its first placeholder.
func (c Candidate) Bound() string {
	if c.Endpoint == "" {
		return c.BaseURL
	}
	bound, _, _ := strings.Cut(c.Endpoint, "?")
	if i := strings.Index(bound, "{"); i >= 0 {
		bound = bound[:strings.LastIndex(bound[:i], "/")+1]
	}
	return bound
}
