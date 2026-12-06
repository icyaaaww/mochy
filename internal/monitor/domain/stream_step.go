package domain

import (
	"time"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// StreamExit is how a stream's command ended. Code is nil when its process
// was lost: the machine restarted, the record is gone, or no exit status
// was kept.
type StreamExit struct{ Code *int }

// Deliver is the commit of b at now: the cursor moves past it, and its
// notice carries its lines and the runs it skipped or lost, with the task
// whenever it carries any. A batch with lines counts as a fire, and ends a
// monitor that is not recurring. With exit
// the command has ended: the notice is the stream's last, sent whatever
// it carries, and the monitor ends exited.
func (m Monitor) Deliver(b Batch, exit *StreamExit, now time.Time) Step {
	now = ms(now)
	r := m
	r.StreamOffset = b.Cursor
	stream := b.Stream
	n := &inboxdomain.MonitorNotice{ID: string(r.ID), Description: r.Description, Status: inboxdomain.MonitorFired,
		Output: b.Output, Stream: &stream}
	if b.Lines() > 0 {
		r.Fires++
		r.LastFiredAt = now
	}
	if b.Lines() > 0 || stream.Held != nil || stream.Lost != nil {
		// It carries the task: the model acts on the output it points at.
		n.Prompt = r.Prompt
	}
	n.Fire = r.Fires
	switch {
	case exit != nil:
		r = r.end(EndExited, now)
		n.Status, n.Exit = inboxdomain.MonitorExited, exit.Code
	case b.Lines() > 0 && !r.Recurring:
		r = r.end(EndDone, now)
	}
	return Step{Row: r, Notice: n, Visible: true}
}

// EndStream ends a stream at now for reason, its cursor where it is. Only
// a world that is gone is told to the model; a delete or the expiry ends
// quietly.
func (m Monitor) EndStream(reason EndReason, now time.Time) Step {
	r := m.end(reason, ms(now))
	s := Step{Row: r, Visible: true}
	if reason == EndEnvironmentGone {
		s.Notice = r.endNotice(inboxdomain.MonitorEnvironmentGone, "")
	}
	return s
}
