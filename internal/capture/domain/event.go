// Package domain holds the capture rules: consent by capture time, the
// recording vocabulary and bundle, the index row a recording summarizes to,
// which uploaded events are admitted, and request redaction. It imports
// only stdlib and kernel.
package domain

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// SchemaVersion is the bundle format the frontend reads and writes.
const SchemaVersion = 1

// Identity names the conversation an observation belongs to: the old ids,
// UserID the owner, ThreadID the tree, SessionID the branch.
type Identity struct {
	UserID    string `json:"user_id"`
	ThreadID  string `json:"thread_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
}

// Event is one observation. Body is base64 on the wire and holds bytes seen
// at the I/O boundary, never a reserialized substitute. Wall and monotonic
// clocks are separate (At vs OffsetMS).
type Event struct {
	Identity
	ID           string          `json:"id"`
	RecordingID  string          `json:"recording_id"`
	Source       string          `json:"source"`
	Kind         string          `json:"kind"`
	ConnectionID string          `json:"connection_id,omitempty"`
	CallID       string          `json:"call_id,omitempty"`
	DeviceID     string          `json:"device_id,omitempty"`
	PageID       string          `json:"page_id,omitempty"`
	Sequence     int64           `json:"sequence"`
	At           time.Time       `json:"at"`
	OffsetMS     float64         `json:"offset_ms"`
	ReceivedAt   time.Time       `json:"received_at"`
	Body         []byte          `json:"body,omitempty"`
	Meta         json.RawMessage `json:"meta,omitempty"`
}

// Bundle is a stored recording, the format the frontend opens.
type Bundle struct {
	SchemaVersion int     `json:"schema_version"`
	Events        []Event `json:"events"`
}

// The two sources of a recording.
const (
	SourceClient = "client"
	SourceServer = "server"
)

// SortEvents orders events by (At, Sequence), keeping ties in place.
func SortEvents(events []Event) {
	slices.SortStableFunc(events, func(a, b Event) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Sequence, b.Sequence))
	})
}

var (
	legacyHistoryPath = regexp.MustCompile(`^/api/v1/sessions/([^/]+)$`)
	nativeHistoryPath = regexp.MustCompile(`^/api/branches/([^/]+)/(?:messages|history)$`)
	nativeForkPath    = regexp.MustCompile(`^/api/trees/([^/]+)/fork$`)
	nativeBranchAdmit = regexp.MustCompile(`^/api/branches/([^/]+)/(?:messages|send-now|continue|regenerate)$`)
)

// SessionHistoryRead reports whether a client API call is an allowlisted turn
// exchange (legacy session history read, native branch history/messages read,
// or native run admission POST) and returns the tree or branch id that must
// belong to the turn. POST /api/trees creates a new tree and carries no id in
// its path, so it returns ("", true).
func SessionHistoryRead(method, raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	switch method {
	case http.MethodGet:
		if m := legacyHistoryPath.FindStringSubmatch(u.Path); m != nil {
			return m[1], true
		}
		if m := nativeHistoryPath.FindStringSubmatch(u.Path); m != nil {
			return m[1], true
		}
	case http.MethodPost:
		if u.Path == "/api/trees" {
			return "", true
		}
		if m := nativeForkPath.FindStringSubmatch(u.Path); m != nil {
			return m[1], true
		}
		if m := nativeBranchAdmit.FindStringSubmatch(u.Path); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// ErrBadTurnID is a turn id that is not a UUID.
var ErrBadTurnID = errors.New("capture: turn id must be a UUID")

// ParseTurnID reads a UUID in the forms the old parser took (canonical,
// urn:uuid:, braced, bare hex) and returns it canonical and lower-case.
func ParseTurnID(s string) (string, error) {
	switch {
	case len(s) == 36+9 && strings.EqualFold(s[:9], "urn:uuid:"):
		s = s[9:]
	case len(s) == 38 && s[0] == '{' && s[37] == '}':
		s = s[1:37]
	case len(s) == 32:
		s = s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
	}
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return "", ErrBadTurnID
	}
	raw := s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	if _, err := hex.DecodeString(raw); err != nil {
		return "", ErrBadTurnID
	}
	return strings.ToLower(s), nil
}
