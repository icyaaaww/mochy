package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// MonitorStream is what a stream monitor's notice adds: the lines it
// delivers (Lines of them, spanning bytes From to To of the command's
// output), whether any delivered line was cut short (Cut), the earlier lines
// it skipped because they did not fit (Held), and before them the output
// rotated away before it was read (Lost). A notice that delivers no lines
// has none.
type MonitorStream struct {
	Lines int          `json:"lines,omitempty"`
	From  int64        `json:"from,omitempty"`
	To    int64        `json:"to,omitempty"`
	Cut   bool         `json:"cut,omitempty"`
	Held  *MonitorHeld `json:"held,omitempty"`
	Lost  *MonitorLost `json:"lost,omitempty"`
}

// MonitorHeld is a run of a stream's lines a notice did not deliver: they
// stay readable in the command's output, bytes From to To.
type MonitorHeld struct {
	Lines int   `json:"lines"`
	From  int64 `json:"from"`
	To    int64 `json:"to"`
}

// MonitorLost is a run of a stream's output that was rotated away before
// it was read: bytes From to To are gone, with whatever lines they held.
type MonitorLost struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// delivers reports whether s hands the model any of the stream's output,
// delivered, skipped or lost. A nil s delivers none.
func (s *MonitorStream) delivers() bool {
	return s != nil && (s.Lines > 0 || s.Held != nil || s.Lost != nil)
}

// writeLines writes s's lost run, its skipped run, then the lines it
// delivers, each as element content: the oldest output first. Byte offsets
// on <monitor-output> are included whenever Lost, Held, or Cut is present so
// MonitorOutput can read skipped or truncated bytes; when bare is true and
// none of those is present, the escaped lines are emitted directly without a
// <monitor-output> wrapper.
func (s *MonitorStream) writeLines(b *strings.Builder, lines string, bare bool) {
	hasGap := s.Lost != nil || s.Held != nil || s.Cut
	if l := s.Lost; l != nil {
		b.WriteString(`<monitor-lost from="` + i64(l.From) + `" to="` + i64(l.To) + `">`)
		b.WriteString(l.sentence())
		b.WriteString("</monitor-lost>\n")
	}
	if h := s.Held; h != nil {
		b.WriteString(`<monitor-held lines="` + strconv.Itoa(h.Lines) + `" from="` + i64(h.From) + `" to="` + i64(h.To) + `">`)
		b.WriteString(h.sentence())
		b.WriteString("</monitor-held>\n")
	}
	if s.Lines > 0 {
		if bare && !hasGap {
			writeEscapedLine(b, lines)
			return
		}
		if hasGap {
			b.WriteString(`<monitor-output from="` + i64(s.From) + `" to="` + i64(s.To) + `">`)
		} else {
			b.WriteString("<monitor-output>")
		}
		b.WriteString(xmlText.Replace(lines))
		b.WriteString("</monitor-output>\n")
	}
}

// plainLines is writeLines in prose.
func (s *MonitorStream) plainLines(lines string) string {
	var out string
	if l := s.Lost; l != nil {
		out += "\n" + l.sentence()
	}
	if h := s.Held; h != nil {
		out += "\n" + h.sentence()
	}
	if s.Lines > 0 {
		out += fmt.Sprintf("\nOutput (%d lines, bytes %d-%d):\n%s", s.Lines, s.From, s.To, xmlText.Replace(lines))
	}
	return out
}

func (h MonitorHeld) sentence() string {
	return fmt.Sprintf("%d earlier lines were not delivered; they are in the output at bytes %d-%d, readable with MonitorOutput.",
		h.Lines, h.From, h.To)
}

func (l MonitorLost) sentence() string {
	return fmt.Sprintf("The output at bytes %d-%d was dropped as the output rotated, before it was read; it is gone.", l.From, l.To)
}

// exitWhy says how a stream's command ended: lost (no exit code), silent
// (no line delivered, skipped or lost), failed, or done, in that order,
// as the reader most needs to know it.
func (m MonitorNotice) exitWhy() string {
	switch {
	case m.Exit == nil:
		return "its command's process was lost (the machine restarted or the process is gone)"
	case m.Fire == 0 && !m.Stream.delivers():
		return "its command exited without producing any output (exit code " + strconv.Itoa(*m.Exit) + ")"
	case *m.Exit != 0:
		return "its command failed (exit code " + strconv.Itoa(*m.Exit) + ")"
	}
	return "its command's output ended (exit code 0)"
}

// exitAttr is an exited stream's exit code, or lost when it has none.
func (m MonitorNotice) exitAttr() string {
	if m.Exit == nil {
		return "lost"
	}
	return strconv.Itoa(*m.Exit)
}

func i64(n int64) string { return strconv.FormatInt(n, 10) }
