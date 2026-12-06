package domain

import "time"

// Bucket is a stream's line budget: BucketLines lines, refilled
// continuously at BucketRefill lines a minute, one taken per line a notice
// delivers. It only cuts a notice short, never stops the stream. It lives
// in memory: a new attempt starts it full. It counts in time, a line's
// worth being perLine, so a line comes back exactly when its time has
// passed.
type Bucket struct {
	credit time.Duration
	at     time.Time
}

// perLine is how long the bucket takes to refill one line.
const perLine = time.Minute / BucketRefill

// NewBucket is a full bucket at now.
func NewBucket(now time.Time) Bucket { return Bucket{credit: BucketLines * perLine, at: now} }

func (b *Bucket) refill(now time.Time) {
	if now.After(b.at) {
		b.credit = min(BucketLines*perLine, b.credit+now.Sub(b.at))
		b.at = now
	}
}

// Lines is how many lines a notice may carry at now.
func (b *Bucket) Lines(now time.Time) int {
	b.refill(now)
	return int(b.credit / perLine)
}

// Wait is how long until a notice may carry a line, zero when one may now.
func (b *Bucket) Wait(now time.Time) time.Duration {
	b.refill(now)
	return max(perLine-b.credit, 0)
}

// Take spends n lines at now.
func (b *Bucket) Take(n int, now time.Time) {
	b.refill(now)
	b.credit = max(b.credit-time.Duration(n)*perLine, 0)
}

// Pace is when a stream's waiting lines go out, at the pace the model
// takes them in: at most one of its notices waits unclaimed in the
// branch's inbox. The first waiting line asks, StreamPoll later, whether
// the last notice still waits, and again every StreamPoll while it does;
// lines that come meanwhile gather. Once it is claimed (or withdrawn, or
// gone, or was never sent) all of them go at once. An attempt starts
// knowing nothing of the last notice, so its first lines ask as well; the
// exit's notice does not wait.
type Pace struct {
	// poll is when to ask about the last notice next; zero while no line
	// waits.
	poll time.Time
	// due is when the lines go, once a poll found the last notice taken.
	due time.Time
}

// Arrived records that lines are waiting at now.
func (p *Pace) Arrived(now time.Time) {
	if p.poll.IsZero() && p.due.IsZero() {
		p.poll = now.Add(StreamPoll)
	}
}

// Due is when to act next, and whether that is a poll of the last notice
// rather than a delivery; zero when nothing waits.
func (p Pace) Due() (at time.Time, poll bool) {
	if !p.due.IsZero() {
		return p.due, false
	}
	return p.poll, !p.poll.IsZero()
}

// Polled records the answer of a poll at now: a notice still unclaimed is
// asked about again later; once it is not, the lines go now.
func (p *Pace) Polled(unclaimed bool, now time.Time) {
	if unclaimed {
		p.poll = now.Add(StreamPoll)
		return
	}
	*p = Pace{due: now}
}

// Idle records that no line waits any more: a notice took them, and now
// waits unclaimed itself, or they were rotated away before it went.
func (p *Pace) Idle() { *p = Pace{} }
