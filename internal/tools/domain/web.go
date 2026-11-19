package domain

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Input rules of WebSearch and WebFetch (5c7889d web_search.go,
// web_fetch.go, ported from Claude Code's WebSearchTool and WebFetchTool).

// SearchHits is how many hits one search asks for (the old Firecrawl
// default; the tool takes no limit).
const SearchHits = 10

// MaxFetchURL caps a WebFetch URL (Claude Code's 2000: room for a signed
// URL, little for exfiltration).
const MaxFetchURL = 2000

var (
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrMissingQuery = errors.New("Missing query")
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrBothDomainFilters = errors.New("Cannot specify both allowed_domains and blocked_domains in the same request")
)

// CheckSearch reports what is wrong with a search's input.
func CheckSearch(query string, allowed, blocked []string) error {
	switch {
	case strings.TrimSpace(query) == "":
		return ErrMissingQuery
	case len(allowed) > 0 && len(blocked) > 0:
		return ErrBothDomainFilters
	}
	return nil
}

// FetchURL is raw checked for WebFetch (5c7889d validateWebFetchURL),
// before any fetcher: at most MaxFetchURL bytes, with a host, without
// credentials and not a literal loopback, private or link-local IP; http
// is upgraded to https. A hosted backend reaches the page itself, so this
// is the only check its fetches get; a host name the direct fetcher
// resolves is the dial guard's to judge.
func FetchURL(raw string) (string, error) {
	if len(raw) > MaxFetchURL {
		return "", fmt.Errorf("URL exceeds maximum length of %d characters", MaxFetchURL)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return "", fmt.Errorf("Invalid URL %q. The URL provided could not be parsed.", raw)
	}
	if u.User != nil {
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return "", fmt.Errorf("Invalid URL %q. URLs with embedded credentials are not allowed.", raw)
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return "", fmt.Errorf("Invalid URL %q. Private/loopback addresses are not allowed.", raw)
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	return u.String(), nil
}
