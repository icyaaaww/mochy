package domain_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/monitor/domain"
)

func stream(r func(*domain.Request)) domain.Request {
	req := domain.Request{Description: "watch log", Prompt: "report errors", Command: str("tail -f log | grep --line-buffered ERROR")}
	if r != nil {
		r(&req)
	}
	return req
}

// A command without interval_ms, at or cron is a stream: no tick, no expiry
// unless given one, always runs until exit (rejects recurring false), on
// its own work kind. With neither and no command the request is refused as
// before.
func TestAdmitStream(t *testing.T) {
	m, err := domain.Admit(stream(nil), origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case m.Source() != domain.SourceStream || m.Source().WorkKind() != domain.KindStream:
		t.Fatalf("source %v, kind %v", m.Source(), m.Source().WorkKind())
	case !m.NextAt.IsZero() || !m.ExpiresAt.IsZero() || !m.At.IsZero() || m.Interval != 0:
		t.Fatalf("times %+v", m)
	case !m.Recurring || !m.HasCommand() || m.StreamOffset != 0:
		t.Fatalf("stream %+v", m)
	}
	exp, err := domain.Admit(stream(func(r *domain.Request) { r.Recurring = boolean(true); r.ExpiresInMS = msOf(time.Hour) }), origin, t0)
	if err != nil || !exp.Recurring || !exp.ExpiresAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("a stream with an expiry: %+v, %v", exp, err)
	}
	if _, err := domain.Admit(stream(func(r *domain.Request) { r.Recurring = boolean(false) }), origin, t0); !errors.Is(err, domain.ErrRejected) {
		t.Fatalf("a stream with recurring=false was not rejected: %v", err)
	}
	if _, err := domain.Admit(stream(func(r *domain.Request) { r.ExpiresInMS = msOf(31 * 24 * time.Hour) }), origin, t0); err == nil {
		t.Fatal("a stream expiring past 30 days was admitted")
	}
	if _, err := domain.Admit(stream(func(r *domain.Request) { r.Command = str("  ") }), origin, t0); err == nil {
		t.Fatal("a blank command was admitted as a stream")
	}
	clock, err := domain.Admit(every(10*time.Minute), origin, t0)
	if err != nil || clock.Source() != domain.SourceClock || clock.Source().WorkKind() != domain.KindFire {
		t.Fatalf("an interval monitor's source %v, %v", clock.Source(), err)
	}
	// A cron rule is a time too: with a command it is a check, not a stream.
	o := origin
	o.Zone = time.UTC
	wall, err := domain.Admit(stream(func(r *domain.Request) { r.Cron = str("0 9 * * *") }), o, t0)
	if err != nil || wall.Source() != domain.SourceClock || wall.NextAt.IsZero() {
		t.Fatalf("a cron monitor with a command: source %v, next %v, %v", wall.Source(), wall.NextAt, err)
	}
	if _, err := domain.Admit(stream(func(r *domain.Request) { r.Timezone = str("Asia/Shanghai") }), o, t0); err == nil || !strings.Contains(err.Error(), "only for cron") {
		t.Fatalf("a command with a timezone and no cron: %v", err)
	}
}

// A stream shows no schedule: its view and entry leave next and expiry
// empty, and it says it is a stream.
func TestStreamViews(t *testing.T) {
	m, err := domain.Admit(stream(nil), origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	v, e := m.View(), m.Entry()
	if !v.Stream || v.NextAt != "" || v.ExpiresAt != "" || v.IntervalMS != 0 || v.At != "" {
		t.Fatalf("view %+v", v)
	}
	if e.Schedule != "stream" || e.NextFireAt != "" || e.ExpiresAt != "" {
		t.Fatalf("entry %+v", e)
	}
	if clock, _ := domain.Admit(every(10*time.Minute), origin, t0); clock.Source() != domain.SourceClock || clock.View().Stream {
		t.Fatal("an interval monitor's view says stream")
	}
}

func TestStreamKeys(t *testing.T) {
	id := domain.NewID("x1")
	if got := string(domain.StreamKey(id)); got != "monitor:"+string(id)+":stream" {
		t.Fatalf("start key %s", got)
	}
	m := streamMonitor(t)
	m.StreamOffset = 4096
	if got := m.StreamNoticeKey(); got != "monitor:"+string(m.ID)+":o4096" {
		t.Fatalf("a delivery's notice key %s", got)
	}
	if got := m.EndStream(domain.EndExpired, t0).Row.StreamNoticeKey(); got != "monitor:"+string(m.ID)+":end" {
		t.Fatalf("the end's notice key %s", got)
	}
}

// lines are the text of each line b delivers.
func lines(b domain.Batch) []string {
	if b.Output == "" {
		return nil
	}
	return strings.Split(b.Output, "\n")
}

// Lines split on '\n', "\r\n" reads as one, each is trimmed and a blank
// one is no line; the bytes a line spans include its newline. A line not
// ended yet waits, and is not read twice.
func TestPendingSplitsLines(t *testing.T) {
	p := domain.NewPending(100)
	p.Add([]byte("a\r\n\n  b \npar"), 100)
	p.Add([]byte("tial"), 112)
	b := p.Batch(200, false)
	if got := lines(b); strings.Join(got, "|") != "a|b" {
		t.Fatalf("lines %q", got)
	}
	if b.Stream.From != 100 || b.Stream.To != 109 || b.Cursor != 109 || b.Stream.Held != nil || b.Lines() != 2 {
		t.Fatalf("batch %+v", b)
	}
	p.Delivered(b)
	if p.Waiting() {
		t.Fatal("a delivered batch still waits")
	}
	p.Add([]byte(" line\n\n"), 116)
	b = p.Batch(200, false)
	if got := lines(b); strings.Join(got, "|") != "partial line" || b.Stream.From != 109 || b.Stream.To != 122 || b.Cursor != 123 {
		t.Fatalf("the line read in two reads: %q %+v", got, b)
	}
}

// Only blank lines wait for nothing, but the cursor still passes them.
func TestPendingBlankLinesAreNoEvent(t *testing.T) {
	p := domain.NewPending(0)
	p.Add([]byte("\n \r\n\t\n"), 0)
	if p.Waiting() {
		t.Fatal("blank lines wait")
	}
	if b := p.Batch(200, false); b.Lines() != 0 || b.Stream.Held != nil || b.Cursor != 6 {
		t.Fatalf("batch %+v", b)
	}
}

// A line is cut to 1000 characters, the last an ellipsis; a line with no
// newline yet keeps only its start in memory however long it grows.
func TestPendingCutsLongLines(t *testing.T) {
	p := domain.NewPending(0)
	long := strings.Repeat("é", 1500)
	p.Add([]byte(long+"\n"), 0)
	b := p.Batch(200, false)
	if got := lines(b); len(got) != 1 || utf8.RuneCountInString(got[0]) != domain.MaxLineRunes || !strings.HasSuffix(got[0], "…") ||
		!strings.HasPrefix(long, strings.TrimSuffix(got[0], "…")) {
		t.Fatalf("cut line of %d runes", utf8.RuneCountInString(b.Output))
	}
	if b.Stream.To != int64(len(long)+1) {
		t.Fatalf("the cut line spans %d-%d, want all its bytes", b.Stream.From, b.Stream.To)
	}
	p.Delivered(b)
	chunk := []byte(strings.Repeat("x", 64<<10))
	off := int64(len(long) + 1)
	for range 64 {
		p.Add(chunk, off)
		off += int64(len(chunk))
	}
	p.Add([]byte("\n"), off)
	b = p.Batch(200, false)
	if got := lines(b); len(got) != 1 || got[0] != strings.Repeat("x", domain.MaxLineRunes-1)+"…" {
		t.Fatalf("a 4 MiB line delivered as %d runes", utf8.RuneCountInString(b.Output))
	}
}

// The whitespace a line starts with does not use up what a line keeps, a
// line is blank only when it holds nothing else, and the ellipsis marks
// a line whose kept start is short of what it held, not one that only
// trailed off in whitespace.
func TestPendingKeepsWhatALineSays(t *testing.T) {
	for _, c := range []struct {
		name, raw, want string
	}{
		{"indented far", strings.Repeat(" ", 4000) + "ALERT", "ALERT"},
		{"indented, then long", strings.Repeat(" ", 3500) + strings.Repeat("a", 1000), strings.Repeat("a", 1000)},
		{"wide characters past the bytes kept", strings.Repeat("\U0001F600", 1001), strings.Repeat("\U0001F600", domain.MaxLineRunes-1) + "…"},
		{"text, then only spaces", "done" + strings.Repeat(" ", 5000), "done"},
		{"spaces in two reads", strings.Repeat("\t", 3000) + "|" + strings.Repeat(" ", 3000) + "ok", "ok"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := domain.NewPending(0)
			raw := strings.ReplaceAll(c.raw, "|", "")
			if i := strings.Index(c.raw, "|"); i >= 0 {
				p.Add([]byte(c.raw[:i]), 0)
				p.Add([]byte(c.raw[i+1:]+"\n"), int64(i))
			} else {
				p.Add([]byte(raw+"\n"), 0)
			}
			if got := lines(p.Batch(200, false)); len(got) != 1 || got[0] != c.want {
				t.Fatalf("line %q (%d runes), want %d runes", got, utf8.RuneCountInString(strings.Join(got, "")), utf8.RuneCountInString(c.want))
			}
		})
	}
	p := domain.NewPending(0)
	p.Add([]byte(strings.Repeat(" ", 9000)+"\n"), 0)
	if p.Waiting() {
		t.Fatal("a line of spaces waits")
	}
}

// numbered is n lines "line 0" ... of width bytes each, newline included.
func numbered(n, width int) []byte {
	var sb strings.Builder
	for i := range n {
		l := fmt.Sprintf("line %d", i)
		sb.WriteString(l + strings.Repeat(".", width-len(l)-1) + "\n")
	}
	return []byte(sb.String())
}

// Lines that do not fit a notice keep the newest: the older ones are
// reported as a skipped run from the cursor, and memory keeps no more than
// one notice's lines however many wait.
func TestPendingKeepsTheNewest(t *testing.T) {
	p := domain.NewPending(0)
	p.Add(numbered(10000, 20), 0)
	b := p.Batch(200, false)
	got := lines(b)
	if len(got) != domain.BucketLines || !strings.HasPrefix(got[0], "line 9800.") || !strings.HasPrefix(got[199], "line 9999.") {
		t.Fatalf("delivered %d lines from %q", len(got), got[0])
	}
	want := inboxdomain.MonitorHeld{Lines: 9800, From: 0, To: 9800 * 20}
	if h := b.Stream.Held; h == nil || *h != want || b.Stream.From != 9800*20 || b.Stream.To != 200000 || b.Cursor != 200000 {
		t.Fatalf("held %+v, batch %+v", h, b.Stream)
	}
	if kept := domain.KeptLines(p); kept > domain.BucketLines {
		t.Fatalf("memory keeps %d lines", kept)
	}
	// Fewer tokens than lines: the newest still go, the rest are skipped.
	b = p.Batch(50, false)
	if got := lines(b); len(got) != 50 || !strings.HasPrefix(got[0], "line 9950.") || b.Stream.Held.Lines != 9950 {
		t.Fatalf("50 of them: %d from %q, held %+v", len(got), got[0], b.Stream.Held)
	}
	// Long lines fill the characters first.
	p = domain.NewPending(0)
	p.Add(numbered(40, 1001), 0)
	b = p.Batch(200, false)
	if n := utf8.RuneCountInString(b.Output); n > domain.MaxNoticeRunes || b.Lines() != 31 || b.Stream.Held.Lines != 9 {
		t.Fatalf("%d lines of %d characters, held %+v", b.Lines(), n, b.Stream.Held)
	}
}

// Output rotated away before it was read is reported lost, never as lines
// MonitorOutput could read: the lines read before it, and the line it cut
// into up to its newline, go with it. A loss goes with the next line, or
// the exit, not on its own; lines skipped after it are held from its end.
func TestPendingReportsRotatedOutput(t *testing.T) {
	p := domain.NewPending(0)
	p.Add([]byte("one\ntwo\nthr"), 0)
	p.Add([]byte("ee\nfour\n"), 5000)
	b := p.Batch(200, false)
	if got := strings.Join(lines(b), "|"); got != "four" {
		t.Fatalf("lines %q", got)
	}
	want := inboxdomain.MonitorLost{From: 0, To: 5003}
	if l := b.Stream.Lost; l == nil || *l != want || b.Stream.Held != nil || b.Cursor != 5008 || b.Stream.From != 5003 {
		t.Fatalf("lost %+v, held %+v, cursor %d", l, b.Stream.Held, b.Cursor)
	}

	p = domain.NewPending(0)
	p.Add([]byte("x\n"), 9000)
	if p.Waiting() {
		t.Fatal("a loss with no line after it goes on its own")
	}
	p.Add([]byte("half"), 9002)
	if b := p.Batch(200, true); b.Lines() != 1 || b.Stream.Lost == nil || *b.Stream.Lost != (inboxdomain.MonitorLost{From: 0, To: 9002}) {
		t.Fatalf("the exit after a loss: %+v", b.Stream)
	}

	p = domain.NewPending(0)
	p.Add([]byte("cut"), 100)
	if b := p.Batch(200, true); b.Lines() != 0 || *b.Stream.Lost != (inboxdomain.MonitorLost{From: 0, To: 103}) || b.Cursor != 103 {
		t.Fatalf("an exit inside the cut line: %+v", b)
	}

	p = domain.NewPending(0)
	p.Add(append([]byte("tail\n"), numbered(300, 10)...), 1000)
	b = p.Batch(200, false)
	if l, h := b.Stream.Lost, b.Stream.Held; l == nil || l.To != 1005 || h == nil || h.Lines != 100 || h.From != 1005 || h.To != 2005 {
		t.Fatalf("lines skipped after a loss: lost %+v, held %+v", l, h)
	}
}

// The last batch takes the line being read, and moves past all output.
func TestPendingFinalTakesTheTail(t *testing.T) {
	p := domain.NewPending(0)
	p.Add([]byte("done\nno newline"), 0)
	b := p.Batch(200, true)
	if got := strings.Join(lines(b), "|"); got != "done|no newline" || b.Cursor != 15 || b.Stream.To != 15 {
		t.Fatalf("final %q %+v", got, b)
	}
	q := domain.NewPending(7)
	if b := q.Batch(200, true); b.Lines() != 0 || b.Cursor != 7 || b.Stream.Held != nil {
		t.Fatalf("an empty final %+v", b)
	}
}

// The bucket holds 200 lines, refills 100 a minute continuously, spends a
// line per line delivered, and says how long until the next one; a line's
// time adds up to a whole line however it is cut.
func TestBucket(t *testing.T) {
	b := domain.NewBucket(t0)
	if n := b.Lines(t0); n != 200 {
		t.Fatalf("a new bucket gives %d", n)
	}
	b.Take(150, t0)
	if n := b.Lines(t0.Add(30 * time.Second)); n != 100 {
		t.Fatalf("after 30s: %d, want 50 left and 50 refilled", n)
	}
	if n := b.Lines(t0.Add(time.Hour)); n != 200 {
		t.Fatalf("refilled past its size: %d", n)
	}
	b.Take(200, t0.Add(time.Hour))
	if n, w := b.Lines(t0.Add(time.Hour)), b.Wait(t0.Add(time.Hour)); n != 0 || w != 600*time.Millisecond {
		t.Fatalf("empty: %d lines, wait %v", n, w)
	}
	if w := b.Wait(t0.Add(time.Hour + 300*time.Millisecond)); w != 300*time.Millisecond {
		t.Fatalf("half a line in: wait %v", w)
	}
	if w := b.Wait(t0.Add(time.Hour + 600*time.Millisecond)); w != 0 {
		t.Fatalf("a line in: wait %v", w)
	}
	b = domain.NewBucket(t0)
	b.Take(200, t0)
	at := t0
	for range 10 {
		at = at.Add(60 * time.Millisecond)
		b.Lines(at)
	}
	if n, w := b.Lines(at), b.Wait(at); n != 1 || w != 0 {
		t.Fatalf("ten refills of 60 ms: %d lines, wait %v", n, w)
	}
}

// The first waiting line asks about the last notice 200 ms later, and
// lines after it do not move that; while the notice waits unclaimed it is
// asked again every 200 ms, and once it is not the lines go at once. A
// sent notice, or lines rotated away, leave nothing due.
func TestPace(t *testing.T) {
	var p domain.Pace
	if at, _ := p.Due(); !at.IsZero() {
		t.Fatalf("nothing waits, due %v", at)
	}
	p.Arrived(t0)
	p.Arrived(t0.Add(150 * time.Millisecond))
	if at, poll := p.Due(); !at.Equal(t0.Add(domain.StreamPoll)) || !poll {
		t.Fatalf("first poll due %v poll %v", at, poll)
	}
	p.Polled(true, t0.Add(domain.StreamPoll))
	if at, poll := p.Due(); !at.Equal(t0.Add(2*domain.StreamPoll)) || !poll {
		t.Fatalf("still unclaimed: due %v poll %v", at, poll)
	}
	claimed := t0.Add(2 * domain.StreamPoll)
	p.Polled(false, claimed)
	p.Arrived(claimed.Add(time.Millisecond))
	if at, poll := p.Due(); !at.Equal(claimed) || poll {
		t.Fatalf("claimed: due %v poll %v", at, poll)
	}
	p.Idle()
	if at, _ := p.Due(); !at.IsZero() {
		t.Fatalf("a sent notice with nothing behind it is due %v", at)
	}
}

func streamMonitor(t *testing.T) domain.Monitor {
	t.Helper()
	m, err := domain.Admit(stream(nil), origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A delivery moves the cursor and counts a fire when it carries lines,
// staying active across consecutive batches until the command exits. An
// exit that carries only skipped or lost output carries the task too, but
// counts no fire.
func TestDeliver(t *testing.T) {
	m := streamMonitor(t)
	p := domain.NewPending(0)
	p.Add([]byte("ERROR one\n"), 0)
	s := m.Deliver(p.Batch(200, false), nil, t0)
	n := s.Notice
	if s.Row.StreamOffset != 10 || s.Row.Fires != 1 || !s.Row.LastFiredAt.Equal(t0) || !s.Row.Active() || !s.Visible {
		t.Fatalf("row %+v", s.Row)
	}
	if n == nil || n.Status != inboxdomain.MonitorFired || n.Fire != 1 || n.Output != "ERROR one" || n.Prompt != m.Prompt ||
		n.Stream == nil || n.Stream.Lines != 1 || n.Exit != nil {
		t.Fatalf("notice %+v", n)
	}
	p2 := domain.NewPending(10)
	p2.Add([]byte("ERROR two\n"), 10)
	s2 := s.Row.Deliver(p2.Batch(200, false), nil, t0.Add(time.Second))
	if s2.Row.StreamOffset != 20 || s2.Row.Fires != 2 || !s2.Row.Active() {
		t.Fatalf("second batch row %+v", s2.Row)
	}
	lost := domain.NewPending(0)
	lost.Add([]byte("gone"), 500)
	code := 0
	s = m.Deliver(lost.Batch(200, true), &domain.StreamExit{Code: &code}, t0)
	if n := s.Notice; n.Prompt != m.Prompt || n.Fire != 0 || n.Stream.Lost == nil || s.Row.Fires != 0 {
		t.Fatalf("an exit with only lost output: %+v", n)
	}
}

// The exit's notice says how the command ended in one of three ways, or
// that its process was lost; it carries the task only with lines.
func TestDeliverExit(t *testing.T) {
	code := func(c int) domain.StreamExit { return domain.StreamExit{Code: &c} }
	m := streamMonitor(t)
	fired := m
	fired.Fires = 3
	tail := domain.NewPending(0)
	tail.Add([]byte("last words"), 0)
	for _, c := range []struct {
		name string
		m    domain.Monitor
		b    domain.Batch
		exit domain.StreamExit
		says []string
	}{
		{"silent", m, domain.NewPending(0).Batch(200, true), code(0), []string{`exit="0"`, "exited without producing any output (exit code 0)"}},
		{"failed", fired, domain.NewPending(0).Batch(200, true), code(2), []string{`exit="2"`, "its command failed (exit code 2)"}},
		{"ended", fired, domain.NewPending(0).Batch(200, true), code(0), []string{`exit="0"`, "its command's output ended (exit code 0)"}},
		{"lost", fired, domain.NewPending(0).Batch(200, true), domain.StreamExit{}, []string{`exit="lost"`, "process was lost"}},
		{"with its last lines", m, tail.Batch(200, true), code(0), []string{"<monitor-task", "last words", "its command's output ended"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := c.m.Deliver(c.b, &c.exit, t0)
			if s.Row.EndReason != domain.EndExited || s.Notice == nil || s.Notice.Status != inboxdomain.MonitorExited {
				t.Fatalf("step %+v", s)
			}
			text := inboxdomain.MonitorContent(*s.Notice)
			it, _, err := inboxdomain.NewItem("i1", "b1", "o1", inboxdomain.TaskNotice, inboxdomain.Queued, text, "k", t0)
			if err != nil {
				t.Fatal(err)
			}
			model := it.ModelText()
			for _, want := range c.says {
				if !strings.Contains(model, want) {
					t.Errorf("notice lacks %q:\n%s", want, model)
				}
			}
			if task := strings.Contains(model, "<monitor-task"); task != (c.b.Lines() > 0) {
				t.Errorf("carries the task: %v with %d lines", task, c.b.Lines())
			}
		})
	}
}

// A stream ends without reading for a delete, the expiry or a gone world;
// only the gone world tells the model.
func TestEndStream(t *testing.T) {
	m := streamMonitor(t)
	m.StreamOffset = 77
	for reason, notice := range map[domain.EndReason]bool{domain.EndBranchDeleted: false, domain.EndExpired: false,
		domain.EndEnvironmentGone: true} {
		s := m.EndStream(reason, t0)
		if s.Row.EndReason != reason || s.Row.StreamOffset != 77 || (s.Notice != nil) != notice || !s.Visible {
			t.Errorf("%s: %+v", reason, s)
		}
	}
}

// A line cut short sets Stream.Cut so the notice keeps from/to byte offsets
// (even in slim mode) for MonitorOutput to read the full line.
func TestCutLongLineSetsStreamCutAndKeepsOffsets(t *testing.T) {
	short := domain.NewPending(100)
	short.Add([]byte("short line\n"), 100)
	sb := short.Batch(10, false)
	if sb.Stream.Cut {
		t.Fatalf("short line set Cut=true: %+v", sb.Stream)
	}

	long := domain.NewPending(200)
	raw := strings.Repeat("x", domain.MaxLineRunes+50) + "\n"
	long.Add([]byte(raw), 200)
	lb := long.Batch(10, false)
	if !lb.Stream.Cut || lb.Stream.From != 200 || lb.Stream.To != 200+int64(len(raw)) {
		t.Fatalf("long line batch = %+v, want Cut=true From=200 To=%d", lb.Stream, 200+len(raw))
	}
	m := streamMonitor(t)
	step := m.Deliver(lb, nil, t0)
	it, _, err := inboxdomain.NewItem("i1", "b1", "o1", inboxdomain.TaskNotice, inboxdomain.Queued,
		inboxdomain.MonitorContent(*step.Notice), "k-cut", t0)
	if err != nil {
		t.Fatal(err)
	}
	wantAttr := `<monitor-output from="200" to="1251">`
	for name, rendered := range map[string]string{"full": it.ModelText(), "slim": it.ModelTextSlim()} {
		if !strings.Contains(rendered, wantAttr) {
			t.Errorf("%s cut-line notice missing %q:\n%s", name, wantAttr, rendered)
		}
	}
}
