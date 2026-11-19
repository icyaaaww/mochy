package egress

import "github.com/mochyai/mochy/internal/egress/domain"

// The seam value types are defined once in egress/domain (D-int-37).
type (
	Location  = domain.Location
	Target    = domain.Target
	Request   = domain.Request
	Auth      = domain.Auth
	Attempt   = domain.Attempt
	AuthSlot  = domain.AuthSlot
	Readiness = domain.Readiness
	Error     = domain.Error
	Kind      = domain.Kind
	Reason    = domain.Reason
)

const PlaceholderKey = domain.PlaceholderKey

// RedactURL is the one redaction rule of a recorded URL.
func RedactURL(raw string) string { return domain.RedactURL(raw) }

const (
	LocationServer  = domain.LocationServer
	LocationBrowser = domain.LocationBrowser
	LocationMachine = domain.LocationMachine
)

const (
	KindNotReady    = domain.KindNotReady
	KindBlocked     = domain.KindBlocked
	KindUnreachable = domain.KindUnreachable
	KindInterrupted = domain.KindInterrupted
	KindRedirected  = domain.KindRedirected
)

const (
	ReasonReady                  = domain.ReasonReady
	ReasonNoBrowserExecutor      = domain.ReasonNoBrowserExecutor
	ReasonBrowserExecutorExpired = domain.ReasonBrowserExecutorExpired
	ReasonMachineOffline         = domain.ReasonMachineOffline
	ReasonMachineRevoked         = domain.ReasonMachineRevoked
	ReasonMachineNoRelay         = domain.ReasonMachineNoRelay
	ReasonMachineBusy            = domain.ReasonMachineBusy
	ReasonLocationInvalid        = domain.ReasonLocationInvalid
	ReasonForbiddenHeader        = domain.ReasonForbiddenHeader
	ReasonPrivateNetwork         = domain.ReasonPrivateNetwork
	ReasonMixedContent           = domain.ReasonMixedContent
	ReasonInvalidRequest         = domain.ReasonInvalidRequest
	ReasonDispatchTimeout        = domain.ReasonDispatchTimeout
	ReasonExecutorLost           = domain.ReasonExecutorLost
	ReasonCallerLost             = domain.ReasonCallerLost
	ReasonStreamBroken           = domain.ReasonStreamBroken
)
