package domain

import (
	"strconv"
	"strings"
	"time"
)

// View is a monitor as the panel lists it. Times are RFC 3339 UTC with the
// milliseconds a monitor keeps (stamp); an unset one is left out.
type View struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	IntervalMS  int64  `json:"interval_ms,omitempty"`
	At          string `json:"at,omitempty"`
	HasCommand  bool   `json:"has_command"`
	Command     string `json:"command,omitempty"`
	Recurring   bool   `json:"recurring"`
	Status      string `json:"status"`
	Fires       int    `json:"fires"`
	CheckErrors int    `json:"check_errors"`
	NextAt      string `json:"next_at"`
	ExpiresAt   string `json:"expires_at"`
	LastError   string `json:"last_error,omitempty"`
	LastFiredAt string `json:"last_fired_at,omitempty"`
	CreatedAt   string `json:"created_at"`
	EndedAt     string `json:"ended_at,omitempty"`
	Branch      string `json:"branch"`
}

// View is m as the panel lists it.
func (m Monitor) View() View {
	return View{ID: string(m.ID), Description: m.Description, Prompt: m.Prompt, IntervalMS: m.Interval.Milliseconds(),
		At: stamp(m.At), HasCommand: m.HasCommand(), Command: m.Command, Recurring: m.Recurring, Status: m.Status(),
		Fires: m.Fires, CheckErrors: m.CheckErrors, NextAt: stamp(m.NextAt), ExpiresAt: stamp(m.ExpiresAt),
		LastError: m.LastError, LastFiredAt: stamp(m.LastFiredAt), CreatedAt: stamp(m.CreatedAt), EndedAt: stamp(m.EndedAt),
		Branch: string(m.Branch)}
}

// Entry is a monitor as MonitorList shows it to the model.
type Entry struct {
	TaskID      string `json:"task_id"`
	Description string `json:"description"`
	Schedule    string `json:"schedule"`
	HasCommand  bool   `json:"has_command"`
	Status      string `json:"status"`
	Fires       int    `json:"fires"`
	NextFireAt  string `json:"next_fire_at"`
	ExpiresAt   string `json:"expires_at"`
	LastError   string `json:"last_error"`
}

// Entry is m as MonitorList shows it.
func (m Monitor) Entry() Entry {
	return Entry{TaskID: string(m.ID), Description: m.Description, Schedule: m.Schedule(), HasCommand: m.HasCommand(),
		Status: m.Status(), Fires: m.Fires, NextFireAt: stamp(m.NextAt), ExpiresAt: stamp(m.ExpiresAt), LastError: m.LastError}
}

// Receipt is the Monitor tool's result: absolute times, since the model
// has no clock of its own to check them against.
type Receipt struct {
	TaskID     string `json:"task_id"`
	NextFireAt string `json:"next_fire_at"`
	ExpiresAt  string `json:"expires_at"`
}

// Receipt is the result of creating m, or of replaying its creation.
func (m Monitor) Receipt() Receipt {
	return Receipt{TaskID: string(m.ID), NextFireAt: stamp(m.NextAt), ExpiresAt: stamp(m.ExpiresAt)}
}

// Schedule is "every 10m" for an interval monitor, "at <RFC 3339>" for a
// one-time one.
func (m Monitor) Schedule() string {
	if m.Once() {
		return "at " + stamp(m.At)
	}
	var b strings.Builder
	d := m.Interval
	for _, u := range []struct {
		d    time.Duration
		name string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}, {time.Millisecond, "ms"}} {
		if n := d / u.d; n > 0 {
			b.WriteString(strconv.FormatInt(int64(n), 10) + u.name)
			d -= n * u.d
		}
	}
	return "every " + b.String()
}

// stamp is t in RFC 3339 UTC with its fraction, which is whole
// milliseconds for every time a monitor keeps: a reader comparing next_at
// with its own clock sees the instant the tick is due, not the second
// before it.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
