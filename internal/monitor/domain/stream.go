package domain

import (
	"bytes"
	"strings"
	"unicode/utf8"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// line is one complete line of a stream's output, as a notice carries it:
// trimmed and cut, with the bytes it spans, its newline included, and
// whether it was cut short.
type line struct {
	text       string
	start, end int64
	cut        bool
}

// partialCap is how many bytes of an unfinished line are kept: enough for
// MaxLineRunes runes, whatever their width. The rest is read and dropped.
const partialCap = MaxLineRunes * utf8.UTFMax

// lineSpace is the whitespace a line's start skips before its bytes count
// toward partialCap.
const lineSpace = " \t\r\v\f"

// Pending is a stream's output past its cursor that no delivery has
// carried yet. It keeps only the newest lines that fit one notice, and
// counts the older ones it let go, so its memory stays bounded however
// long the lines wait. The zero value is not ready: use NewPending.
type Pending struct {
	// cursor is where the undelivered output starts: the stream_offset.
	cursor int64
	// next is where the next read starts.
	next int64
	// lines are the newest complete lines that fit one notice.
	lines []line
	runes int
	// held counts the complete lines let go from the front of lines.
	held int
	// lostTo: the output from the cursor to lostTo was rotated away before
	// it was delivered, the lines read from it included; none when it is
	// not past the cursor.
	lostTo int64
	// skipping: the line being read was cut into by rotation, so it is
	// lost up to its newline.
	skipping bool
	// lineStart is where the line being read starts: just past the last
	// newline read.
	lineStart int64
	// partial is the line being read from its first non-blank byte, at
	// most partialCap bytes; cut records that more than whitespace was
	// dropped past them.
	partial []byte
	cut     bool
}

// NewPending is the output of a stream whose cursor is at cursor, read
// from there.
func NewPending(cursor int64) *Pending {
	return &Pending{cursor: cursor, next: cursor, lineStart: cursor}
}

// Waiting reports whether a delivery would carry a line. Skipped or lost
// output does not go on its own: it waits for a line, or the exit, to go
// with.
func (p *Pending) Waiting() bool { return len(p.lines) > 0 }

// Add takes the chunk data read at start, which is at or after Next: a
// later start means the output in between was rotated away. Lines split
// on '\n' ("\r\n" reads as one), are trimmed, and a blank one is no line.
func (p *Pending) Add(data []byte, start int64) {
	if start > p.next {
		// All output before start is gone: what waits of it is lost, and
		// so is the line start cut into, up to its newline.
		p.lines, p.runes, p.held = nil, 0, 0
		p.lostTo, p.skipping = start, true
		p.next = start
		p.resetLine(start)
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			p.keepPartial(data)
			p.next += int64(len(data))
			return
		}
		p.keepPartial(data[:i])
		p.next += int64(i + 1)
		p.endLine(p.next)
		data = data[i+1:]
	}
}

// keepPartial keeps b, the next bytes of the line being read: whitespace
// at the line's start is skipped, and past partialCap the rest is dropped.
func (p *Pending) keepPartial(b []byte) {
	if p.skipping {
		return
	}
	if len(p.partial) == 0 {
		b = bytes.TrimLeft(b, lineSpace)
	}
	if room := partialCap - len(p.partial); len(b) > room {
		p.cut = p.cut || len(bytes.TrimSpace(b[room:])) > 0
		b = b[:room]
	}
	p.partial = append(p.partial, b...)
}

func (p *Pending) resetLine(start int64) {
	p.partial, p.cut, p.lineStart = p.partial[:0], false, start
}

// endLine ends the line being read at end, keeping it when it is not
// blank and letting the oldest kept lines go while they do not fit one
// notice. A line rotation cut into ends the loss instead.
func (p *Pending) endLine(end int64) {
	text, wasCut := cutLine(p.partial, p.cut)
	start := p.lineStart
	p.resetLine(end)
	if p.skipping {
		p.lostTo, p.skipping = end, false
		return
	}
	if text == "" {
		return
	}
	n := utf8.RuneCountInString(text)
	if len(p.lines) > 0 {
		n++ // the newline between it and the line before
	}
	p.lines = append(p.lines, line{text: text, start: start, end: end, cut: wasCut})
	p.runes += n
	for len(p.lines) > BucketLines || p.runes > MaxNoticeRunes {
		p.dropOldest()
	}
}

func (p *Pending) dropOldest() {
	p.runes -= utf8.RuneCountInString(p.lines[0].text)
	if len(p.lines) > 1 {
		p.runes--
	}
	p.lines = p.lines[1:]
	p.held++
}

// cutLine is a raw line as a notice carries it: trimmed, invalid UTF-8
// replaced, and at most MaxLineRunes runes, the last an ellipsis when
// anything was cut, here or, with cut, before raw was kept. The bool
// reports whether the returned line was cut short.
func cutLine(raw []byte, cut bool) (string, bool) {
	s := strings.TrimSpace(strings.ToValidUTF8(string(raw), "\uFFFD"))
	if s == "" || !cut && utf8.RuneCountInString(s) <= MaxLineRunes {
		return s, false
	}
	n := 0
	for i := range s {
		if n == MaxLineRunes-1 {
			s = s[:i]
			break
		}
		n++
	}
	return strings.TrimSpace(s) + "…", true
}

// Batch is one delivery's share of a stream's output.
type Batch struct {
	// Stream is the lines it delivers and the run it skipped.
	Stream inboxdomain.MonitorStream
	// Output is the delivered lines, one per line.
	Output string
	// Cursor is where the stream's cursor moves once it commits: past the
	// last newline it read, or, at the exit, past the whole output.
	Cursor int64
}

// Lines is how many lines b delivers.
func (b Batch) Lines() int { return b.Stream.Lines }

// Batch is the delivery of the newest of the waiting lines, at most n of
// them; the older ones are reported as skipped, after the output that was
// lost. final, at the exit, also ends the line being read and moves the
// cursor past all output read.
func (p *Pending) Batch(n int, final bool) Batch {
	lines, held := p.lines, p.held
	cursor, lostTo := p.lineStart, p.lostTo
	if final {
		if p.skipping {
			lostTo = p.next
		} else if text, wasCut := cutLine(p.partial, p.cut); text != "" {
			lines = append(lines[:len(lines):len(lines)], line{text: text, start: p.lineStart, end: p.next, cut: wasCut})
			// The tail joins only this batch's copy; the kept lines may
			// have to fit it within the notice's characters.
			for runesOf(lines) > MaxNoticeRunes {
				lines, held = lines[1:], held+1
			}
		}
		cursor = p.next
	}
	if k := len(lines) - max(n, 0); k > 0 {
		lines, held = lines[k:], held+k
	}
	b := Batch{Cursor: cursor}
	if len(lines) > 0 {
		texts := make([]string, len(lines))
		anyCut := false
		for i, l := range lines {
			texts[i] = l.text
			anyCut = anyCut || l.cut
		}
		b.Output = strings.Join(texts, "\n")
		b.Stream = inboxdomain.MonitorStream{Lines: len(lines), From: lines[0].start, To: lines[len(lines)-1].end, Cut: anyCut}
	}
	from := p.cursor
	if lostTo > p.cursor {
		b.Stream.Lost = &inboxdomain.MonitorLost{From: p.cursor, To: lostTo}
		from = lostTo
	}
	if held > 0 {
		to := b.Cursor
		if len(lines) > 0 {
			to = lines[0].start
		}
		b.Stream.Held = &inboxdomain.MonitorHeld{Lines: held, From: from, To: to}
	}
	return b
}

func runesOf(lines []line) int {
	n := max(len(lines)-1, 0)
	for _, l := range lines {
		n += utf8.RuneCountInString(l.text)
	}
	return n
}

// Delivered moves p past b once b committed. A batch is cut from all that
// waits, so nothing read before it is left; at the exit it took the line
// being read as well.
func (p *Pending) Delivered(b Batch) {
	p.lines, p.runes, p.held, p.cursor = nil, 0, 0, b.Cursor
	if b.Cursor > p.lineStart {
		p.resetLine(b.Cursor)
	}
}
