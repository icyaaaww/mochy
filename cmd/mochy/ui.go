package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// What the person in front of this computer reads: pairing, the connection
// banner, errors. On a terminal it is styled and the wait animates; anywhere
// else (a file, a pipe, tests) it is the same words, one line at a time.

// termInfo is what f can show.
type termInfo struct {
	tty   bool // a terminal: lines can be redrawn in place
	color bool // ANSI styles, unless NO_COLOR (https://no-color.org) or TERM=dumb
}

func detectTerm(f *os.File) termInfo {
	// Not a mode check: /dev/null is a character device but no terminal.
	if !term.IsTerminal(int(f.Fd())) {
		return termInfo{}
	}
	return termInfo{
		tty:   true,
		color: os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && enableANSI(f),
	}
}

// ui writes styled text to one stream.
type ui struct {
	w *os.File
	termInfo
}

func newUI(w *os.File) *ui { return &ui{w: w, termInfo: detectTerm(w)} }

func (u *ui) printf(format string, a ...any) { fmt.Fprintf(u.w, format, a...) }

func (u *ui) style(code, s string) string {
	if !u.color || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (u *ui) bold(s string) string   { return u.style("1", s) }
func (u *ui) dim(s string) string    { return u.style("2", s) }
func (u *ui) red(s string) string    { return u.style("91", s) }
func (u *ui) green(s string) string  { return u.style("92", s) }
func (u *ui) yellow(s string) string { return u.style("93", s) }
func (u *ui) cyan(s string) string   { return u.style("96", s) }

// badge sets s off as the thing to read or type: reversed on a terminal,
// so it stands out on dark and light themes alike.
func (u *ui) badge(s string) string {
	if !u.color {
		return s
	}
	return u.style("1;7", " "+s+" ")
}

// mark prefixes a status line on a terminal; plain output keeps just the words.
func (u *ui) mark(glyph string, paint func(string) string) string {
	if !u.tty {
		return ""
	}
	return paint(glyph) + " "
}

func (u *ui) okMark() string   { return u.mark("✓", u.green) }
func (u *ui) warnMark() string { return u.mark("!", u.yellow) }

// field prints an aligned "label  value" row.
func (u *ui) field(label, value string) {
	u.printf("  %s %s\n", u.dim(fmt.Sprintf("%-10s", label)), value)
}

// fail reports err as the reason the command stopped.
func (u *ui) fail(err error) {
	if u.tty {
		u.printf("%s %s\n", u.red(u.bold("✗")), err)
		return
	}
	u.printf("mochy: %v\n", err)
}

// interrupted answers the first Ctrl-C, which stops gracefully.
func (u *ui) interrupted() {
	if u.tty {
		// Over the echoed ^C (or a wait line, which then redraws below
		// until it ends).
		clear := "\r\n"
		if u.color {
			clear = "\r\x1b[2K"
		}
		u.printf("%s%s %s\n", clear, u.yellow("Stopping…"), u.dim("press Ctrl-C again to quit now"))
		return
	}
	u.printf("mochy: stopping; interrupt again to quit now\n")
}

var spinnerFrames = func() []string {
	if runtime.GOOS == "windows" { // the console's default fonts lack braille
		return []string{"|", "/", "-", `\`}
	}
	return []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
}()

// waitLine shows a wait until deadline: on a terminal one line that redraws
// with a spinner and the time left, elsewhere a single line. problem reports
// a transient failure on it (nil once it recovers); end clears it.
type waitLine struct {
	u        *ui
	msg      string
	deadline time.Time
	stop     chan struct{}
	done     chan struct{}

	mu    sync.Mutex
	note  string
	width int // visible width of the line on screen, to blank it
}

func (u *ui) wait(msg string, deadline time.Time) *waitLine {
	l := &waitLine{u: u, msg: msg, deadline: deadline, stop: make(chan struct{}), done: make(chan struct{})}
	if !u.tty {
		u.printf("%s (expires in %s)...\n", msg, humanDuration(time.Until(deadline)))
		close(l.done)
		return l
	}
	go l.animate()
	return l
}

func (l *waitLine) animate() {
	defer close(l.done)
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for i := 0; ; i++ {
		l.draw(spinnerFrames[i%len(spinnerFrames)])
		select {
		case <-l.stop:
			l.mu.Lock()
			l.u.printf("\r%s\r", strings.Repeat(" ", l.width))
			l.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (l *waitLine) draw(frame string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	left := "expires in " + clock(time.Until(l.deadline))
	plain := frame + " " + l.msg + "  " + left
	styled := l.u.cyan(frame) + " " + l.msg + "  " + l.u.dim(left)
	if l.note != "" {
		plain += "  " + l.note
		styled += "  " + l.u.yellow(l.note)
	}
	w := utf8.RuneCountInString(plain)
	pad := ""
	if w < l.width {
		pad = strings.Repeat(" ", l.width-w)
	}
	l.u.printf("\r%s%s", styled, pad)
	l.width = w
}

func (l *waitLine) problem(err error) {
	if !l.u.tty {
		if err != nil {
			fmt.Fprintf(os.Stderr, "mochy: %v; retrying\n", err)
		}
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.note = ""
	if err != nil {
		l.note = truncate("retrying: "+err.Error(), 60)
	}
}

func (l *waitLine) end() {
	select {
	case <-l.stop:
	default:
		close(l.stop)
	}
	<-l.done
}

// clock shows d as m:ss.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// humanDuration shows d to the nearest minute, or in seconds under a minute.
func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Round(time.Second)/time.Second))
	}
	if m := int(d.Round(time.Minute) / time.Minute); m != 1 {
		return fmt.Sprintf("%d minutes", m)
	}
	return "1 minute"
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
