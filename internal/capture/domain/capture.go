package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// Capture is the index row of one stored recording: a client turn or a
// server model call. Its events live in one bundle; the row holds only
// scalars. UserID is the owner. Completeness is only Incomplete, the set
// of reasons the recording misses part of what happened.
type Capture struct {
	ID         string    `json:"id"`
	Source     string    `json:"source"`
	UserID     string    `json:"user_id"`
	ThreadID   string    `json:"thread_id"`
	RunID      string    `json:"run_id"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Title      string    `json:"title"`
	Preview    string    `json:"preview"`
	Model      string    `json:"model"`
	HasError   bool      `json:"has_error"`
	Incomplete []string  `json:"incomplete"`
	EventCount int       `json:"event_count"`
	Bytes      int64     `json:"bytes"`
	Name       string    `json:"name"`
	Notes      string    `json:"notes"`
	Regression bool      `json:"regression"`
}

// Why a stored recording misses part of what happened.
const (
	IncompleteOutsideConsent = "outside_consent"
	IncompleteRejected       = "rejected"
	IncompleteTruncated      = "truncated"
	IncompletePaused         = "paused"
)

// MarkIncomplete adds reason once.
func (c *Capture) MarkIncomplete(reason string) {
	if !slices.Contains(c.Incomplete, reason) {
		c.Incomplete = append(c.Incomplete, reason)
	}
}

// Summarize derives the row fields the events determine. StartedAt is the
// earliest capture time on the capturing clock; the caller corrects it.
func Summarize(id, source string, events []Event) Capture {
	c := Capture{ID: id, Source: source, Incomplete: []string{}, EventCount: len(events)}
	var end time.Time
	for i, e := range events {
		if i == 0 || e.At.Before(c.StartedAt) {
			c.StartedAt = e.At
		}
		if e.At.After(end) {
			end = e.At
		}
		if c.UserID == "" {
			c.UserID = e.UserID
		}
		if c.ThreadID == "" {
			c.ThreadID = e.ThreadID
		}
		if c.RunID == "" {
			c.RunID = e.RunID
		}
		meta := metaOf(e.Meta)
		switch {
		case KindOf(e.Kind).Error && !metaBool(meta["canceled"]):
			c.HasError = true
		case e.Kind == KindStreamEnd && present(meta["run_error"]):
			c.HasError = true
		case e.Kind == KindRecordingPaused:
			c.MarkIncomplete(IncompletePaused)
		case e.Kind == KindRecordingError && metaString(meta["recording_error"]) == IncompleteTruncated:
			c.MarkIncomplete(IncompleteTruncated)
		case e.Kind == KindProviderConfig && c.Model == "":
			c.Model = metaString(meta["model"])
		}
	}
	if len(events) > 0 {
		c.DurationMS = end.Sub(c.StartedAt).Milliseconds()
	}
	return c
}

// metaOf reads an event's meta object; meta that is not one (absent, or
// any other JSON) has no fields.
func metaOf(raw json.RawMessage) map[string]json.RawMessage {
	meta := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &meta) != nil {
		return map[string]json.RawMessage{}
	}
	return meta
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// metaBool and metaString read a field of another JSON type as its zero
// value, as the old summary did.
func metaBool(raw json.RawMessage) bool {
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return false
	}
	return b
}

func metaString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// CaptureQuery filters the list; empty fields match everything, ErrorsOnly
// keeps only recordings with an error, and ID matches one exactly. The list
// is newest first, ordered by (started_at DESC, id), and After continues it.
type CaptureQuery struct {
	ID, Source, RunID, ThreadID, UserID, Model string
	Regression                                 *bool
	ErrorsOnly                                 bool
	From, To                                   time.Time
	Limit                                      int
	After                                      *CaptureCursor
}

// The list's page size: Limit 0 or less is DefaultPage, at most MaxPage.
const (
	DefaultPage = 100
	MaxPage     = 500
)

// PageSize is q's page size.
func (q CaptureQuery) PageSize() int {
	if q.Limit <= 0 {
		return DefaultPage
	}
	return min(q.Limit, MaxPage)
}

// CaptureCursor is the position of the last row of a page.
type CaptureCursor struct {
	StartedAt time.Time `json:"started_at"`
	ID        string    `json:"id"`
}

var ErrCaptureNotFound = errors.New("recording not found")

// DefaultRetention is how long a recording is kept by default.
const DefaultRetention = 30 * 24 * time.Hour

// ParseRetention reads a retention in days: empty is the default,
// anything else must be a positive whole number of days.
func ParseRetention(raw string) (time.Duration, error) {
	if raw == "" {
		return DefaultRetention, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 {
		return 0, fmt.Errorf("retention must be a positive whole number of days, got %q", raw)
	}
	return time.Duration(days) * 24 * time.Hour, nil
}
