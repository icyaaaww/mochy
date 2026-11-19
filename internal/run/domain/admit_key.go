package domain

import (
	"fmt"
	"strings"
)

// MaxAdmitKeyLen bounds a client key, which is indexed with the owner.
const MaxAdmitKeyLen = 256

// ParseAdmitKey preserves the client's opaque identifier. Colons belong
// to server-generated wake and delegation keys. An empty key lets a
// compatibility caller generate its own request identifier.
func ParseAdmitKey(s string) (AdmitKey, error) {
	if len(s) > MaxAdmitKeyLen {
		return "", fmt.Errorf("%w: id must be at most %d bytes", ErrInvalidRun, MaxAdmitKeyLen)
	}
	if strings.Contains(s, ":") {
		return "", fmt.Errorf("%w: id %q must not contain ':'", ErrInvalidRun, s)
	}
	return AdmitKey(s), nil
}
