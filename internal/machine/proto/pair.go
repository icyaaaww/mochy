package proto

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// The pairing requests the daemon sends over HTTP, under /api/machine/v1.
const (
	PathPairStart    = "/machine/v1/pair/start"
	PathPairPoll     = "/machine/v1/pair/poll"
	PathPairFinalize = "/machine/v1/pair/finalize"
	// PathConnect is the WebSocket of this protocol.
	PathConnect = "/machine/ws"
)

type PairStartRequest struct {
	PublicKey     []byte `json:"public_key"`
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	ClientVersion string `json:"client_version"`
}

type PairStartResponse struct {
	PairID    string `json:"pair_id"`
	Code      string `json:"code"`
	ExpiresIn int    `json:"expires_in"`
	// VerifyURL approves this pairing in one click. It carries a secret, so
	// the daemon only hands it to the browser and never prints it.
	// DevicesURL is where the code is typed instead. Both are empty when the
	// server knows no web address.
	VerifyURL  string `json:"verify_url,omitempty"`
	DevicesURL string `json:"devices_url,omitempty"`
}

// PairSignedRequest authenticates poll and finalize with the pairing key.
type PairSignedRequest struct {
	PairID string `json:"pair_id"`
	Sig    []byte `json:"sig"`
}

// Pairing states poll returns.
const (
	PairPending   = "pending"
	PairConfirmed = "confirmed"
)

// How the web user approved: by opening VerifyURL, or by typing the code.
const (
	PairViaLink = "link"
	PairViaCode = "code"
)

type PairPollResponse struct {
	Status       string `json:"status"`
	AccountLabel string `json:"account_label,omitempty"`
	MachineName  string `json:"machine_name,omitempty"`
	ConfirmedVia string `json:"confirmed_via,omitempty"`
}

type PairFinalizeResponse struct {
	MachineID string `json:"machine_id"`
}

// DecodeStrict unmarshals one request body, rejecting unknown fields and
// trailing data.
func DecodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data after JSON value")
	}
	return nil
}
