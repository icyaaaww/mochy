package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// CSI, OSC (BEL or ST terminated) and two-byte escape sequences.
	ansiPattern   = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[0-?@-Z\\-_]`)
	promptPattern = regexp.MustCompile(`(?i)(?:[?:>$#]|\[[a-z/]+\]|\([a-z/]+\))\s*$`)
)

// Normalize turns raw terminal output into text a model can read: escape
// sequences are removed, CRLF becomes LF, and a line redrawn with carriage
// returns keeps only its last drawing (910e189 shellsession/text.go).
func Normalize(raw []byte) string {
	text := ansiPattern.ReplaceAllString(string(raw), "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.Contains(text, "\r") {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "\r") {
			continue
		}
		kept := ""
		for _, segment := range strings.Split(line, "\r") {
			if segment != "" {
				kept = segment
			}
		}
		lines[i] = kept
	}
	return strings.Join(lines, "\n")
}

// LooksLikePrompt reports whether normalized output ends in an unterminated
// line that resembles an input prompt such as "Continue? [y/N] " or ">>> ".
func LooksLikePrompt(text string) bool {
	if text == "" || strings.HasSuffix(text, "\n") {
		return false
	}
	last := text[strings.LastIndexByte(text, '\n')+1:]
	if strings.TrimSpace(last) == "" {
		return false
	}
	return promptPattern.MatchString(last)
}

// TailLines returns at most maxBytes from the end of text, starting at a
// line boundary when one is available.
func TailLines(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	cut := len(text) - maxBytes
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	text = text[cut:]
	if i := strings.IndexByte(text, '\n'); i >= 0 && i < len(text)-1 {
		text = text[i+1:]
	}
	return text
}

// RetainLimit bounds the output one read returns: the newest RetainLimit
// bytes since the cursor; older ones are only counted (910e189
// shellsession TailLimit).
const RetainLimit = 1 << 20

// Tail is raw output read from offset From on, keeping the newest
// RetainLimit bytes.
type Tail struct {
	From  int64
	buf   []byte
	total int64 // bytes added
}

// Add appends b, read at the end of what was added so far.
func (t *Tail) Add(b []byte) {
	t.total += int64(len(b))
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - RetainLimit; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
}

// End is the offset after the last byte added.
func (t *Tail) End() int64 { return t.From + t.total }

// Unread is the output from offset at on, normalized, and the offset it
// ends at. Bytes before what the tail kept are reported as dropped, a
// character the cut split included. Unless final, a trailing character
// whose bytes have not all arrived is left for the next read.
func (t *Tail) Unread(at int64, final bool) (string, int64) {
	kept := t.End() - int64(len(t.buf))
	at = max(at, t.From)
	from := max(at, kept)
	b := t.buf[from-kept:]
	for skipped := 0; from > at && len(b) > 0 && skipped < utf8.UTFMax-1 && !utf8.RuneStart(b[0]); skipped++ {
		b, from = b[1:], from+1
	}
	if !final {
		b = holdBack(b)
	}
	text := Normalize(b)
	if dropped := from - at; dropped > 0 {
		text = fmt.Sprintf("[%d bytes dropped]\n", dropped) + text
	}
	return text, from + int64(len(b))
}

// holdBack drops a trailing character whose remaining bytes have not
// arrived; invalid bytes pass through.
func holdBack(b []byte) []byte {
	for start := len(b) - 1; start >= 0 && start >= len(b)-(utf8.UTFMax-1); start-- {
		if !utf8.RuneStart(b[start]) {
			continue
		}
		if utf8.FullRune(b[start:]) {
			return b
		}
		return b[:start]
	}
	return b
}

// Prompt detection for a background terminal session (910e189
// shellsession detect, biz/tool_detach.go:265-283).
const (
	// AwaitInputSilence is how long output must pause before a prompt-like
	// tail is reported as possibly waiting for input.
	AwaitInputSilence = 5 * time.Second
	// HintTailBytes bounds the output a hint quotes.
	HintTailBytes = 2000
	// promptTailBytes is how much of the output's end prompt matching reads.
	promptTailBytes = 4096
)

// Prompt reports a silent session's possible prompt once per silence:
// new output re-arms it.
type Prompt struct{ reported int64 }

// PromptAfter reports nothing until output past offset seen arrives; -1
// accepts any output.
func PromptAfter(seen int64) Prompt { return Prompt{reported: seen} }

// Due reports whether the output, total bytes so far and quiet for
// quiet, should be reported now; it then counts as reported.
func (p *Prompt) Due(t *Tail, quiet time.Duration) bool {
	if quiet < AwaitInputSilence || t.End() == p.reported {
		return false
	}
	text, _ := t.Unread(t.End()-promptTailBytes, false)
	if !LooksLikePrompt(text) {
		return false
	}
	p.reported = t.End()
	return true
}

// AwaitingInputText is the task notice of a background session that went
// quiet and may wait for input. It is only a hint, so it leaves the
// judgement to the model.
func AwaitingInputText(id, tail string) string {
	if tail != "" {
		return fmt.Sprintf("Background session %s quiet for %gs (may be waiting for input). Last output:\n%s\nYou will be notified when it completes.",
			id, AwaitInputSilence.Seconds(), tail)
	}
	return fmt.Sprintf("Background session %s quiet for %gs (may be waiting for input; no new output since last check). You will be notified when it completes.",
		id, AwaitInputSilence.Seconds())
}
