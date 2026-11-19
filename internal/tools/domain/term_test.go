package domain

import (
	"strings"
	"testing"
	"time"
)

// Port of 910e189 shellsession TestNormalize.
func TestNormalize(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"plain":            {"hello\n", "hello\n"},
		"crlf":             {"a\r\nb\r\n", "a\nb\n"},
		"sgr colour":       {"\x1b[1;31merror\x1b[0m\n", "error\n"},
		"cursor movement":  {"\x1b[2K\x1b[1Gdone\n", "done\n"},
		"osc title bel":    {"\x1b]0;title\x07prompt$ ", "prompt$ "},
		"osc title st":     {"\x1b]2;title\x1b\\x", "x"},
		"two byte escape":  {"\x1b=ok\x1b7\x1b8\x1bM", "ok"},
		"progress redraw":  {"1%\r50%\r100%\n", "100%\n"},
		"trailing cr kept": {"working\r", "working"},
		"empty":            {"", ""},
		"utf8":             {"\x1b[32m完成\x1b[0m\r\n", "完成\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Normalize([]byte(tc.raw)); got != tc.want {
				t.Fatalf("Normalize(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// Port of 910e189 shellsession TestLooksLikePrompt.
func TestLooksLikePrompt(t *testing.T) {
	for text, want := range map[string]bool{
		"Continue? [y/N] ":            true,
		"Overwrite (yes/no) ":         true,
		"Password:":                   true,
		"Enter name: ":                true,
		">>> ":                        true,
		"root@host:/# ":               true,
		"user@host:~$ ":               true,
		"log\nProceed? ":              true,
		"[Y/n]":                       true,
		"Building step 3\n":           false,
		"Continue? [y/N]\n":           false,
		"Downloading 45%":             false,
		"compiling":                   false,
		"":                            false,
		"prompt?\n   ":                false,
		"Installing packages (3/10) ": false,
	} {
		if got := LooksLikePrompt(text); got != want {
			t.Errorf("LooksLikePrompt(%q) = %v, want %v", text, got, want)
		}
	}
}

// Port of 910e189 shellsession TestTailLines.
func TestTailLines(t *testing.T) {
	if got := TailLines("short", 10); got != "short" {
		t.Fatalf("short = %q", got)
	}
	if got := TailLines("aaaa\nbbbb\ncc", 8); got != "bbbb\ncc" {
		t.Fatalf("line boundary = %q", got)
	}
	// No usable boundary keeps the raw byte tail.
	if got := TailLines("abcdefghij", 4); got != "ghij" {
		t.Fatalf("no boundary = %q", got)
	}
	// A cut inside a character drops what is left of it.
	if got := TailLines("文文文", 4); got != "文" {
		t.Fatalf("character boundary = %q", got)
	}
}

func tailOf(from int64, chunks ...string) *Tail {
	t := &Tail{From: from}
	for _, c := range chunks {
		t.Add([]byte(c))
	}
	return t
}

// Port of 910e189 TestInteractReturnsOnlyOutputSinceLastRead: a read
// returns what follows the cursor and where it ends.
func TestUnreadSinceCursor(t *testing.T) {
	tl := tailOf(0, "one\n", "two\n")
	if got, end := tl.Unread(4, false); got != "two\n" || end != 8 {
		t.Fatalf("unread = %q %d", got, end)
	}
	// A tail read from a later offset counts from it.
	if got, end := tailOf(8, "three\n").Unread(8, false); got != "three\n" || end != 14 {
		t.Fatalf("from 8 = %q %d", got, end)
	}
}

// Port of 910e189 TestInteractReportsDroppedBytes.
func TestUnreadReportsDroppedBytes(t *testing.T) {
	tl := tailOf(0, strings.Repeat("a", 10), strings.Repeat("b", RetainLimit))
	want := "[10 bytes dropped]\n" + strings.Repeat("b", RetainLimit)
	if got, _ := tl.Unread(0, false); got != want {
		t.Fatalf("output prefix %q, len %d", got[:30], len(got))
	}
}

// Port of 910e189 TestInteractDropsCutCharacterAfterOverwrite.
func TestUnreadDropsCutCharacter(t *testing.T) {
	// Two bytes past the limit: the oldest kept byte is the last of a "文".
	tl := tailOf(0, strings.Repeat("文", RetainLimit/3+1))
	want := "[3 bytes dropped]\n" + strings.Repeat("文", RetainLimit/3)
	if got, _ := tl.Unread(0, false); got != want {
		t.Fatalf("output prefix %q, len %d", got[:30], len(got))
	}
}

// Ports of 910e189 TestInteractHoldsBackIncompleteCharacter,
// TestInteractPassesInvalidBytesThrough and TestFinalFlushesIncompleteCharacter.
func TestUnreadCharacterBoundaries(t *testing.T) {
	char := "文"
	tl := tailOf(0, "ok "+char[:2])
	got, end := tl.Unread(0, false)
	if got != "ok " || end != 3 {
		t.Fatalf("first = %q %d", got, end)
	}
	tl.Add([]byte(char[2:] + "\n"))
	if got, _ := tl.Unread(end, false); got != char+"\n" {
		t.Fatalf("second = %q", got)
	}
	if got, _ := tailOf(0, "bin\xff\x80").Unread(0, false); got != "bin\xff\x80" {
		t.Fatalf("invalid = %q", got)
	}
	if got, _ := tailOf(0, "end "+char[:2]).Unread(0, true); got != "end "+char[:2] {
		t.Fatalf("final = %q", got)
	}
}

// Port of 910e189 TestInteractNormalizesOutput.
func TestUnreadNormalizes(t *testing.T) {
	if got, _ := tailOf(0, "\x1b[31mred\x1b[0m\r\n10%\r100%\n").Unread(0, false); got != "red\n100%\n" {
		t.Fatalf("normalized = %q", got)
	}
}

// Ports of 910e189 TestDetectReportsPromptOncePerSilence,
// TestDetectIgnoresNonPromptOutput and TestDetectRearmsAfterNewOutput.
func TestPromptOncePerSilence(t *testing.T) {
	p := PromptAfter(-1)
	tl := tailOf(0, "Continue? [y/N] ")
	if p.Due(tl, AwaitInputSilence-time.Millisecond) {
		t.Fatal("reported before the silence")
	}
	if !p.Due(tl, AwaitInputSilence) {
		t.Fatal("prompt not reported after the silence")
	}
	if p.Due(tl, 3*AwaitInputSilence) {
		t.Fatal("one silence reported twice")
	}
	tl.Add([]byte("y\nAgain? "))
	if !p.Due(tl, AwaitInputSilence) {
		t.Fatal("new output did not re-arm")
	}
	q := PromptAfter(-1)
	if q.Due(tailOf(0, "Building step 3\n"), time.Minute) {
		t.Fatal("non-prompt output reported")
	}
	q = PromptAfter(-1)
	if q.Due(&Tail{}, time.Minute) {
		t.Fatal("no output reported")
	}
	// Port of 910e189 TestStalePromptDoesNotCutTheAnswerShort: the prompt
	// being answered (output up to the cursor) is not reported again.
	q = PromptAfter(16)
	if q.Due(tailOf(0, "Continue? [y/N] "), time.Minute) {
		t.Fatal("the answered prompt was reported")
	}
}

// Port of 910e189 biz TestAwaitingInputNotificationDisplayAndText (text
// part; the system-reminder display belongs to the notice format).
func TestAwaitingInputText(t *testing.T) {
	got := AwaitingInputText("task", "Continue? [y/N] ")
	want := "Background session task produced no output for 5s and may be waiting for input, or may still be working. Last output:\nContinue? [y/N] \nUse write_stdin to check or respond. You will be notified when it completes."
	if got != want {
		t.Fatalf("text = %q", got)
	}
	if got := AwaitingInputText("task", ""); !strings.Contains(got, "It printed nothing new since it was last checked.\nUse write_stdin") {
		t.Fatalf("empty tail = %q", got)
	}
}
