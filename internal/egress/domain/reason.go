package domain

import (
	"errors"
	"fmt"
)

// Kind is the class of a send failure.
type Kind string

const (
	KindNotReady    Kind = "not_ready"
	KindBlocked     Kind = "blocked"
	KindUnreachable Kind = "unreachable"
	KindInterrupted Kind = "interrupted"
	KindRedirected  Kind = "redirected"
)

// Reason is the typed cause behind a Readiness or an Error. The zero value
// means no specific reason (a plain dial or stream failure).
type Reason string

const (
	ReasonReady                  Reason = "ready"
	ReasonNoBrowserExecutor      Reason = "no_browser_executor"
	ReasonBrowserExecutorExpired Reason = "browser_executor_expired"
	ReasonMachineOffline         Reason = "machine_offline"
	ReasonMachineRevoked         Reason = "machine_revoked"
	ReasonMachineNoRelay         Reason = "machine_no_relay"
	ReasonMachineBusy            Reason = "machine_busy"
	ReasonLocationInvalid        Reason = "location_invalid"
	ReasonForbiddenHeader        Reason = "forbidden_header"
	ReasonPrivateNetwork         Reason = "private_network"
	ReasonMixedContent           Reason = "mixed_content"
	ReasonInvalidRequest         Reason = "invalid_request"
	ReasonDispatchTimeout        Reason = "dispatch_timeout"
	ReasonExecutorLost           Reason = "executor_lost"
	ReasonCallerLost             Reason = "caller_lost"
	ReasonStreamBroken           Reason = "stream_broken"
)

var (
	ErrNoExecutor            = errors.New("egress: no browser executor")
	ErrMachineUnavailable    = errors.New("egress: machine unavailable")
	ErrLocationInvalid       = errors.New("egress: location not available")
	ErrDispatchTimeout       = errors.New("egress: dispatch timeout")
	ErrForbiddenHeader       = errors.New("egress: forbidden header")
	ErrPrivateNetworkBlocked = errors.New("egress: private network blocked")
	ErrMixedContent          = errors.New("egress: mixed content")
	ErrInvalidRequest        = errors.New("egress: invalid request")
	ErrExecutorLost          = errors.New("egress: executor lost")
	ErrCallerLost            = errors.New("egress: caller lost")
	ErrStreamBroken          = errors.New("egress: stream broken")
)

type reasonClass struct {
	kind Kind
	err  error
	// path: the failure is the send location's (the user's computer or
	// browser, or the caller's lease), not the upstream's.
	path bool
}

// reasons is the single classification table: every Reason except Ready
// has exactly one Kind and one sentinel.
var reasons = map[Reason]reasonClass{
	ReasonNoBrowserExecutor:      {KindNotReady, ErrNoExecutor, true},
	ReasonBrowserExecutorExpired: {KindNotReady, ErrNoExecutor, true},
	ReasonMachineOffline:         {KindNotReady, ErrMachineUnavailable, true},
	ReasonMachineRevoked:         {KindNotReady, ErrMachineUnavailable, true},
	ReasonMachineNoRelay:         {KindNotReady, ErrMachineUnavailable, true},
	ReasonMachineBusy:            {KindNotReady, ErrMachineUnavailable, true},
	ReasonLocationInvalid:        {KindNotReady, ErrLocationInvalid, false},
	ReasonDispatchTimeout:        {KindNotReady, ErrDispatchTimeout, true},
	ReasonForbiddenHeader:        {KindBlocked, ErrForbiddenHeader, false},
	ReasonPrivateNetwork:         {KindBlocked, ErrPrivateNetworkBlocked, false},
	ReasonMixedContent:           {KindBlocked, ErrMixedContent, false},
	ReasonInvalidRequest:         {KindBlocked, ErrInvalidRequest, false},
	ReasonExecutorLost:           {KindInterrupted, ErrExecutorLost, true},
	ReasonCallerLost:             {KindInterrupted, ErrCallerLost, true},
	ReasonStreamBroken:           {KindInterrupted, ErrStreamBroken, false},
}

// Kind returns the failure class of r; "" for Ready and the zero Reason.
func (r Reason) Kind() Kind { return reasons[r].kind }

// Path reports whether a failure of reason r is the send location's: the
// user's computer or browser could not carry the request, or the caller's
// lease went. Every channel sent from there fails with it, and none of
// them is to blame.
func (r Reason) Path() bool { return reasons[r].path }

// Error is the only send failure type. MaybeSent=false proves the request
// never reached upstream. Kind and Reason classify it for callers; the text
// is the cause's alone, because the SDK and the run show this text to the
// user inside their own wording, where egress's class would read as part
// of the upstream's.
type Error struct {
	Kind      Kind
	MaybeSent bool
	Reason    Reason
	Err       error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	s := "egress: " + string(e.Kind)
	if e.Reason != "" {
		s += " (" + string(e.Reason) + ")"
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Refuse builds the Error for a classified reason. MaybeSent follows the
// Kind: only Interrupted may have reached upstream. An unclassified reason
// cannot prove anything, so it is reported as Interrupted, MaybeSent=true.
func Refuse(r Reason, detail string) *Error {
	c, ok := reasons[r]
	if !ok {
		c = reasonClass{kind: KindInterrupted, err: ErrStreamBroken}
	}
	err := c.err
	if detail != "" {
		err = fmt.Errorf("%w: %s", c.err, detail)
	}
	return &Error{Kind: c.kind, MaybeSent: c.kind == KindInterrupted, Reason: r, Err: err}
}

// Readiness is a typed readiness verdict.
type Readiness struct {
	OK     bool
	Reason Reason
	Detail string
}

// Ready is the OK verdict.
func Ready() Readiness { return Readiness{OK: true, Reason: ReasonReady} }

// NotReady is the verdict for a NotReady reason.
func NotReady(r Reason, detail string) Readiness {
	return Readiness{Reason: r, Detail: detail}
}

// Err returns the Error a Send must report for this verdict, nil when OK.
func (r Readiness) Err() error {
	if r.OK {
		return nil
	}
	return Refuse(r.Reason, r.Detail)
}
