// Package proto is the versioned frame protocol between the server and a
// machine daemon (cmd/mochy), and the JSON bodies of the pairing requests.
// It imports only stdlib, so the daemon links it without the server. Each
// WS message carries one Message as JSON.
package proto

import (
	"encoding/json"
	"errors"
	"fmt"
)

var (
	// ErrVersion reports a message of a major version this side cannot read.
	ErrVersion = errors.New("proto: unsupported version")
	// ErrMalformed reports a message that does not decode or lacks a field
	// its type requires.
	ErrMalformed = errors.New("proto: malformed message")
)

// Version is major.minor. A reader accepts any minor of its major; new
// fields arrive in new minors and older readers ignore them.
type Version struct {
	Major uint16 `json:"major"`
	Minor uint16 `json:"minor"`
}

// AtLeast reports whether v is at or above o.
func (v Version) AtLeast(o Version) bool {
	return v.Major > o.Major || (v.Major == o.Major && v.Minor >= o.Minor)
}

// Current is the version this package writes.
var Current = Version{Major: 1, Minor: 6}

// Type names a message.
type Type string

const (
	TypeChallenge Type = "challenge" // server → daemon
	TypeHello     Type = "hello"     // daemon → server
	TypeWelcome   Type = "welcome"   // server → daemon
	TypeCall      Type = "call"      // server → daemon
	TypeCancel    Type = "cancel"    // server → daemon
	TypeChunk     Type = "chunk"     // daemon → server
	TypeAck       Type = "ack"       // server → daemon
	TypeClose     Type = "close"     // either way
)

// Message is one frame. Exactly the field named by Type is set.
type Message struct {
	V         Version    `json:"v"`
	Type      Type       `json:"t"`
	Challenge *Challenge `json:"challenge,omitempty"`
	Hello     *Hello     `json:"hello,omitempty"`
	Welcome   *Welcome   `json:"welcome,omitempty"`
	Call      *Call      `json:"call,omitempty"`
	Cancel    *Cancel    `json:"cancel,omitempty"`
	Chunk     *Chunk     `json:"chunk,omitempty"`
	Ack       *Ack       `json:"ack,omitempty"`
	Close     *Close     `json:"close,omitempty"`
}

// Marshal encodes m under the Current version.
func Marshal(m Message) ([]byte, error) {
	m.V = Current
	if err := m.check(); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

// Unmarshal decodes one frame and checks its version and required fields.
func Unmarshal(b []byte) (Message, error) {
	var m Message
	if err := json.Unmarshal(b, &m); err != nil {
		return Message{}, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if m.V.Major != Current.Major {
		return Message{}, fmt.Errorf("%w: %d.%d", ErrVersion, m.V.Major, m.V.Minor)
	}
	if err := m.check(); err != nil {
		return Message{}, err
	}
	return m, nil
}

// Challenge opens a connection: the nonce to sign and the server's range.
type Challenge struct {
	Nonce []byte  `json:"nonce"`
	Min   Version `json:"min"`
	Max   Version `json:"max"`
}

// Hello is the daemon's signed handshake. Sig signs the nonce, MachineID and
// Version as machine/domain.HelloSigningBytes lays them out.
type Hello struct {
	MachineID    string       `json:"machine_id"`
	Version      Version      `json:"version"`
	Capabilities Capabilities `json:"caps"`
	Meta         Meta         `json:"meta"`
	Sig          []byte       `json:"sig,omitempty"`
	// Open lists the calls the daemon still has: running, or ended with
	// chunks not yet acked. The server ends the rest it dispatched before.
	Open []string `json:"open,omitempty"`
}

type Capabilities struct {
	Exec      bool   `json:"exec,omitempty"`
	FS        bool   `json:"fs,omitempty"`
	Process   bool   `json:"process,omitempty"`
	HTTPRelay bool   `json:"httprelay,omitempty"`
	Preview   bool   `json:"preview,omitempty"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
}

type Meta struct {
	DisplayName   string `json:"display_name,omitempty"`
	Hostname      string `json:"hostname,omitempty"`
	OS            string `json:"os,omitempty"`
	Arch          string `json:"arch,omitempty"`
	DaemonVersion string `json:"daemon_version,omitempty"`
	// WorkDir and Shell are where and in what a command runs by default
	// (the old hello's work_dir and shell).
	WorkDir string `json:"work_dir,omitempty"`
	Shell   string `json:"shell,omitempty"`
}

// Welcome admits the daemon under the negotiated version and its epoch.
// MaxMessageBytes is the largest message the server reads from now on.
type Welcome struct {
	Version         Version `json:"version"`
	Epoch           int64   `json:"epoch"`
	MaxMessageBytes int64   `json:"max_message_bytes"`
}

// HandshakeBytes bounds each message before the hello is verified; the
// hello itself fits easily.
const HandshakeBytes = 64 << 10

// MinMessageBytes is the smallest MaxMessageBytes a server may announce; a
// daemon refuses smaller as a misconfigured server.
const MinMessageBytes = 1 << 20

// Call asks the daemon to run one op. The daemon enforces TimeoutMS itself
// and dedupes on ID.
type Call struct {
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	Payload   []byte              `json:"payload,omitempty"`
	Headers   map[string][]string `json:"headers,omitempty"`
	Epoch     int64               `json:"epoch"`
	TimeoutMS int64               `json:"timeout_ms"`
}

type Cancel struct {
	ID string `json:"id"`
}

// Chunk is one body piece. Seq is per call from 1; the daemon keeps a chunk
// until it is acked and resends it after reconnecting.
type Chunk struct {
	ID    string `json:"id"`
	Epoch int64  `json:"epoch"`
	Seq   int64  `json:"seq"`
	Data  []byte `json:"data,omitempty"`
	End   *End   `json:"end,omitempty"`
}

// End closes a body with the daemon's outcome.
type End struct {
	Outcome Outcome `json:"outcome"`
	Detail  string  `json:"detail,omitempty"`
}

type Outcome string

const (
	OutcomeCompleted Outcome = "completed"
	OutcomeFailed    Outcome = "failed"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeTimedOut  Outcome = "timed_out"
)

// Ack confirms chunks up to Seq; Drop tells the daemon to discard the call's
// remaining chunks instead of resending them.
type Ack struct {
	ID   string `json:"id"`
	Seq  int64  `json:"seq"`
	Drop bool   `json:"drop,omitempty"`
}

// Close says why a connection ends.
type Close struct {
	Code   CloseCode `json:"code"`
	Reason string    `json:"reason,omitempty"`
}

type CloseCode string

// What the daemon does on each: it stops for good on revoked (and forgets
// its pairing), replaced and protocol (keeping its key, and telling its
// user to upgrade); it reconnects on every other code.
const (
	// CloseRevoked: the machine is unknown, revoked, or the key did not
	// verify.
	CloseRevoked CloseCode = "revoked"
	// CloseReplaced: a newer connection of the same machine took over.
	CloseReplaced CloseCode = "replaced"
	// CloseProtocol: an incompatible version or malformed traffic.
	CloseProtocol CloseCode = "protocol"
	// CloseUnavailable: the server could not check the machine now (its
	// database failed); never a reason to drop the key.
	CloseUnavailable CloseCode = "unavailable"
	// CloseReconnect: this process gives the connection up (draining);
	// another one takes it.
	CloseReconnect CloseCode = "reconnect"
)

// Final reports whether the daemon stops instead of reconnecting.
func (c CloseCode) Final() bool {
	return c == CloseRevoked || c == CloseReplaced || c == CloseProtocol
}
