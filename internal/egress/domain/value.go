// Package domain holds the egress seam value types and their rules. The
// egress definition package re-exports them as aliases (D-int-37).
package domain

import (
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
)

// Location is where a request leaves from. The zero value is invalid.
type Location string

const (
	LocationServer  Location = "server"
	LocationBrowser Location = "browser"
	LocationMachine Location = "machine"
)

// Valid reports whether l is one of the three locations.
func (l Location) Valid() bool {
	return l == LocationServer || l == LocationBrowser || l == LocationMachine
}

// Target is where to send from. Owner scopes the browser executor lease,
// Machine is used only at LocationMachine, and Caller is the requester's
// liveness token (nil means the provider holds a private one).
type Target struct {
	Location Location
	Owner    kernel.OwnerID
	Machine  kernel.MachineID
	Caller   *kernel.LeaseRef
}

// Request is a fully built model HTTP request. Header carries no
// credential and may be persisted as is. BaseURL is the channel's base
// URL, already redacted (RedactURL), for whoever records the call. Bound
// is the URL the request must stay within (the base URL, or a full
// endpoint up to its model); a sender other than the server refuses a
// request outside it (Guard).
type Request struct {
	ID      kernel.RequestID
	Method  string
	URL     string
	BaseURL string
	Bound   string
	Header  http.Header
	Body    []byte
	Auth    Auth
	Attempt Attempt
	// BlockPrivateNetworks, when true, forces private/loopback/metadata
	// IP blocking on LocationServer regardless of the deployment's base
	// NetPolicy (used for server-only public image downloads).
	BlockPrivateNetworks bool
}

// Auth is the only plaintext credential carrier. The zero value means no
// credential.
type Auth struct {
	Header string
	Prefix string
	Value  kernel.Secret
}

// Attempt is metadata that never goes upstream and carries no credential:
// the lineage of the call and what it calls. Admit is the run's admit key,
// the client's id of the run.
type Attempt struct {
	Tree           kernel.TreeID
	Branch         kernel.BranchID
	Run            kernel.RunID
	Admit          string
	CatalogModelID string
	ChannelID      string
	Format         string
}

// AuthSlot is where the SDK put PlaceholderKey: the query parameter Query
// when it is non-empty, otherwise the header Header as Prefix+PlaceholderKey.
type AuthSlot struct {
	Header string
	Prefix string
	Query  string
}

// PlaceholderKey is the constant key handed to the model clients. It is not
// a credential; the real one travels only in Auth.
const PlaceholderKey = "mochy-egress-placeholder-key"
