package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Names of the shell tools (memory-2#53: one tool per required field).
const (
	ToolExecCommand = "exec_command"
	ToolWriteStdin  = "write_stdin"
)

// Shell yield bounds stated in the tool schemas: exec_command's default and
// cap follow Claude Code's Bash (2m / 10m, floor 250ms); write_stdin's
// bounds follow Codex unified exec.
const (
	ExecYieldDefault  = 120 * time.Second
	ExecYieldMin      = 250 * time.Millisecond
	ExecYieldMax      = 600 * time.Second
	WriteYieldDefault = 250 * time.Millisecond
	WriteYieldMax     = 30 * time.Second
	PollYieldMin      = 5 * time.Second
	PollYieldMax      = 300 * time.Second
	// ForegroundLimit caps a command that cannot move to the background.
	ForegroundLimit = 10 * time.Minute
)

// ExecYield is how long exec_command waits before the command moves to
// the background.
func ExecYield(requestedMs int) time.Duration {
	if requestedMs <= 0 {
		return ExecYieldDefault
	}
	return min(max(time.Duration(requestedMs)*time.Millisecond, ExecYieldMin), ExecYieldMax)
}

// WriteStdinYield is how long write_stdin waits for output: a write
// briefly, a poll (empty chars) at least PollYieldMin.
func WriteStdinYield(chars string, requestedMs int) time.Duration {
	yield := time.Duration(max(requestedMs, 0)) * time.Millisecond
	if chars == "" {
		return min(max(yield, PollYieldMin), PollYieldMax)
	}
	if requestedMs <= 0 {
		return WriteYieldDefault
	}
	return min(max(yield, WriteYieldDefault), WriteYieldMax)
}

// The output budget of exec_command, write_stdin and TaskStop, as in
// Codex (910e189 exec_output.go:11-16).
const (
	ExecMaxOutputTokens = 10_000
	BytesPerToken       = 4
)

// OutputBudget is maxTokens in bytes; zero or less is the default. A large
// request is not capped, as in Codex.
func OutputBudget(maxTokens int) int {
	if maxTokens <= 0 {
		maxTokens = ExecMaxOutputTokens
	}
	return maxTokens * BytesPerToken
}

// NeedsTruncation reports whether output is over the budget, so its full
// text is saved.
func NeedsTruncation(output string, maxTokens int) bool {
	return len(output) > OutputBudget(maxTokens)
}

// Poll is what one look at a command saw: the output since the last
// read, how long the look took, and the exit once it was seen.
type Poll struct {
	Output   string
	Wall     time.Duration
	Exited   bool
	ExitCode int
}

// FormatPoll renders a poll in Codex's unified exec layout, naming id
// while the process runs; saved, when set, says where the full output
// went. The web UI parses the exit, saved and "Output:" lines
// (toolCallFriendly.ts EXEC_RESULT_HEADER), so they stay as they are.
func FormatPoll(id string, p Poll, maxTokens int, saved string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Wall time: %.4f seconds\n", p.Wall.Seconds())
	if p.Exited {
		fmt.Fprintf(&b, "Process exited with code %d\n", p.ExitCode)
	} else {
		fmt.Fprintf(&b, "Process running with session ID %s\n", id)
	}
	output, truncated := TruncateMiddle(p.Output, OutputBudget(maxTokens))
	if truncated {
		fmt.Fprintf(&b, "Original token count: %d\n", (len(p.Output)+BytesPerToken-1)/BytesPerToken)
		if saved != "" {
			b.WriteString(saved + "\n")
		}
	}
	b.WriteString("Output:\n")
	b.WriteString(output)
	return b.String()
}

// SavedNote and UnsavedNote are the saved line of a truncated poll.
func SavedNote(path string) string {
	return "Full output saved to " + path + "; Read or Grep it for the omitted part."
}

func UnsavedNote(reason string) string { return "Full output could not be saved: " + reason }

// ExecSpillPath is where the output a read of session took from offset
// from is saved: one file per read, the same on a rerun.
func ExecSpillPath(session string, from int64) string {
	return fmt.Sprintf("%s%s-%d.txt", spillDir, session, from)
}

// TruncateMiddle keeps the head and tail of text within limit bytes, cut
// on character boundaries.
func TruncateMiddle(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	marker := fmt.Sprintf("\n…%d tokens truncated…\n", (len(text)-limit+BytesPerToken-1)/BytesPerToken)
	keep := max(limit-len(marker), 0)
	head := runeFloor(text, keep/2)
	tail := runeCeil(text, len(text)-(keep-keep/2))
	return text[:head] + marker + text[tail:], true
}

func runeFloor(text string, at int) int {
	for at > 0 && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}

func runeCeil(text string, at int) int {
	for at < len(text) && !utf8.RuneStart(text[at]) {
		at++
	}
	return at
}

// signalNumbers are the signals whose number POSIX fixes.
var signalNumbers = map[string]int{"HUP": 1, "INT": 2, "QUIT": 3, "ILL": 4, "TRAP": 5, "ABRT": 6,
	"KILL": 9, "SEGV": 11, "PIPE": 13, "ALRM": 14, "TERM": 15}

// ExitCode is how a command exited as a shell reports it: its code, or
// 128 plus the signal that killed it (-1 for a signal without a portable
// number).
func ExitCode(code int, signal string) int {
	if signal == "" {
		return code
	}
	if n, ok := signalNumbers[signal]; ok {
		return 128 + n
	}
	return -1
}
