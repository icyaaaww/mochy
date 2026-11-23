package web

import "errors"

// ErrorKind classifies a port-level failure apart from transport detail.
type ErrorKind int

const (
	KindInvalid     ErrorKind = iota + 1 // bad request; nothing was sent
	KindBlocked                          // the dial guard refused an address
	KindUnavailable                      // provider cannot serve this request; nothing was sent
	KindUnreachable                      // DNS, connect or TLS failure
	KindUpstream                         // the upstream answered unusably
)

func (k ErrorKind) String() string {
	switch k {
	case KindInvalid:
		return "invalid"
	case KindBlocked:
		return "blocked"
	case KindUnavailable:
		return "unavailable"
	case KindUnreachable:
		return "unreachable"
	case KindUpstream:
		return "upstream"
	}
	return "unknown"
}

// Error is every non-context failure a provider returns. Cancellation and
// deadline errors are returned bare, never wrapped in Error.
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return "web: " + e.Kind.String()
	}
	return "web: " + e.Kind.String() + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// IsBlocked reports whether err, or an error it wraps, is a dial refusal
// from the injected DialFunc.
func IsBlocked(err error) bool {
	var b interface{ Blocked() bool }
	return errors.As(err, &b) && b.Blocked()
}
