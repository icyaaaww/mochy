package domain

import (
	"net/url"
	"strings"
)

// redactedQuery are the substrings of a query parameter name whose value
// a recording never keeps.
var redactedQuery = []string{"key", "token", "secret", "password", "credential", "authorization", "cookie", "signature"}

// RedactURL drops a URL's userinfo and masks every query value whose name
// looks like a credential. A URL that does not parse is not kept at all.
func RedactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[invalid URL]"
	}
	u.User = nil
	q := u.Query()
	for name := range q {
		lower := strings.ToLower(name)
		for _, marker := range redactedQuery {
			if strings.Contains(lower, marker) {
				q.Set(name, "[redacted]")
				break
			}
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
