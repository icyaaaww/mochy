package domain

import (
	"encoding/json"
	"time"
	"unicode"
)

// StartedBy reports whether the owner had opted in at any point up to t.
func (l ConsentLedger) StartedBy(t time.Time) bool {
	return len(l.periods) > 0 && !t.Before(l.periods[0].From)
}

// Admits is the single storage rule: an event captured at t (on the
// server clock) is stored when a consent period covers it. A marker
// carries no conversation content and is stamped by the capture side after
// the fact (a browser's pause or loss notice), so it only needs the owner
// to have opted in by then.
func (l ConsentLedger) Admits(t time.Time, marker bool) bool {
	return l.ConsentedAt(t) || marker && l.StartedBy(t)
}

// AdmitServer applies the storage rule to one owner's server events
// (server clock, no markers: a server truncation notice is stamped when the
// call was cut). It returns the admitted events and whether any was dropped
// (the recording is then incomplete).
func AdmitServer(events []Event, l ConsentLedger) (kept []Event, dropped bool) {
	kept = make([]Event, 0, len(events))
	for _, e := range events {
		if l.ConsentedAt(e.At) {
			kept = append(kept, e)
		} else {
			dropped = true
		}
	}
	return kept, dropped
}

// Why one uploaded event is refused, for good. Expired refuses a whole
// turn that started before the retention.
const (
	RejectInvalid        = "invalid_event"
	RejectKind           = "kind_not_allowed"
	RejectOutsideConsent = "outside_consent"
	RejectNotOwned       = "thread_not_owned"
	RejectExpired        = "expired"
)

// maxIDBytes bounds an id-like field of an uploaded event.
const maxIDBytes = 200

// validID is whether an id-like field fits its column: at most 200 bytes and
// no control characters (NUL included).
func validID(s string) bool {
	if len(s) > maxIDBytes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// SessionReads is the connections of a turn whose request is an allowlisted
// turn exchange: a history read or run admission for one of the turn's own
// threads or sessions, or a new-tree admission (POST /api/trees, which carries
// no id in its path). An exchange's request and response share its connection.
func SessionReads(events []Event) map[string]bool {
	own := map[string]bool{}
	for _, e := range events {
		own[e.ThreadID], own[e.SessionID] = true, true
	}
	delete(own, "")
	reads := map[string]bool{}
	for _, e := range events {
		if e.Kind != KindAPIRequest || e.ConnectionID == "" {
			continue
		}
		var call struct{ Method, URL string }
		if json.Unmarshal(e.Meta, &call) != nil {
			continue
		}
		if id, ok := SessionHistoryRead(call.Method, call.URL); ok && (id == "" || own[id]) {
			reads[e.ConnectionID] = true
		}
	}
	return reads
}

// RejectReason is why the uploaded event e is refused, "" when it is kept:
// reads are the turn's SessionReads, skew moves the device clock onto the
// server's.
func RejectReason(e Event, reads map[string]bool, l ConsentLedger, skew time.Duration) string {
	for _, id := range []string{e.ID, e.ThreadID, e.SessionID, e.RunID, e.ConnectionID} {
		if !validID(id) {
			return RejectInvalid
		}
	}
	if e.At.IsZero() {
		return RejectInvalid
	}
	// A browser may upload only client kinds, an API exchange only as the
	// turn's own history read; a marker carries no content and may be stamped
	// after consent ended.
	spec := KindOf(e.Kind)
	if !spec.Client || spec.SessionRead && !reads[e.ConnectionID] {
		return RejectKind
	}
	if !l.Admits(e.At.Add(skew), spec.Marker) {
		return RejectOutsideConsent
	}
	return ""
}
