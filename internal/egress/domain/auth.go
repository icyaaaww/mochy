package domain

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ErrPlaceholderMissing: the slot does not hold exactly PlaceholderKey.
var ErrPlaceholderMissing = errors.New("egress: auth slot does not hold the placeholder key")

// Apply writes the credential into h as Header: Prefix+Value. It is the
// last step before bytes leave; the zero Auth writes nothing.
func (a Auth) Apply(h http.Header) {
	if a.Header == "" {
		return
	}
	h.Set(a.Header, a.Prefix+a.Value.Reveal())
}

// TakePlaceholder checks that the slot holds exactly PlaceholderKey and
// removes it from h or rawQuery, returning the new query. Nothing else is
// touched, including other occurrences of the placeholder text. A zero slot
// takes nothing. On error h is unchanged.
func (s AuthSlot) TakePlaceholder(h http.Header, rawQuery string) (string, error) {
	if s.Query != "" {
		return takeQuery(s.Query, rawQuery)
	}
	if s.Header == "" {
		return rawQuery, nil
	}
	v := h.Values(s.Header)
	if len(v) != 1 || v[0] != s.Prefix+PlaceholderKey {
		return rawQuery, errPlaceholder()
	}
	h.Del(s.Header)
	return rawQuery, nil
}

func takeQuery(key, rawQuery string) (string, error) {
	kept := make([]string, 0, strings.Count(rawQuery, "&")+1)
	var values []string
	for part := range strings.SplitSeq(rawQuery, "&") {
		k, v, _ := strings.Cut(part, "=")
		if uk, err := url.QueryUnescape(k); err == nil && uk == key {
			values = append(values, v)
			continue
		}
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(values) != 1 || unescape(values[0]) != PlaceholderKey {
		return rawQuery, errPlaceholder()
	}
	return strings.Join(kept, "&"), nil
}

func unescape(v string) string {
	u, err := url.QueryUnescape(v)
	if err != nil {
		return v
	}
	return u
}

func errPlaceholder() error {
	return &Error{Kind: KindBlocked, Reason: ReasonInvalidRequest,
		Err: fmt.Errorf("%w: %w", ErrInvalidRequest, ErrPlaceholderMissing)}
}
