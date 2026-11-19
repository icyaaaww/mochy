package domain

import (
	"strings"
	"testing"
)

// Port of web_test.go TestValidateWebFetchURL: a URL is checked before any
// fetch, whichever fetcher serves it. A single-label host is left to the
// fetcher: the direct one's dial guard judges what it resolves to.
func TestFetchURL(t *testing.T) {
	for _, tc := range []struct{ name, raw, want, err string }{
		{"https", "https://example.com/page", "https://example.com/page", ""},
		{"http upgraded", "http://example.com/", "https://example.com/", ""},
		{"too long", "https://e.com/" + strings.Repeat("a", MaxFetchURL), "", "exceeds maximum length of 2000"},
		{"unparseable", "://nope", "", "could not be parsed"},
		{"no host", "https:///a", "", "could not be parsed"},
		{"credentials", "https://user:pass@example.com", "", "embedded credentials"},
		{"loopback", "http://127.0.0.1/admin", "", "Private/loopback addresses are not allowed."},
		{"loopback v6", "http://[::1]/", "", "Private/loopback"},
		{"private", "http://10.0.0.5/", "", "Private/loopback"},
		{"link-local", "http://169.254.169.254/latest/meta-data/", "", "Private/loopback"},
		{"public ip", "http://93.184.216.34/", "https://93.184.216.34/", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FetchURL(tc.raw)
			if tc.err == "" && (err != nil || got != tc.want) || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("FetchURL(%q) = %q, %v", tc.raw, got, err)
			}
		})
	}
}
