package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/tool"
)

// Port of output_storage_test.go TestOutputStoragePolicyBoundaries and
// row 16: the old limits; the preview keeps head and tail as valid UTF-8;
// the saved part is cut at PersistLimit and then says partial.
func TestShapeText(t *testing.T) {
	if ResultLimit != 30_000 || PersistLimit != 16<<20 || PreviewBytes != 2_000 {
		t.Fatalf("limits %d %d %d", ResultLimit, PersistLimit, PreviewBytes)
	}
	text := "HEAD\n" + strings.Repeat("完成\n", 100_000) + "stderr tail\n[exit code 3]"
	const ref = "attachment:/n1/0"
	s := ShapeText("Shell", text, ref)
	if s.Spill == nil || s.Spill.Path != ref || s.Saved != text || s.Spill.Bytes != int64(len(text)) {
		t.Fatalf("spill %+v saved %d", s.Spill, len(s.Saved))
	}
	for _, want := range []string{"[Partial preview only; content and result entries may be omitted.]\nHEAD\n",
		"stderr tail\n[exit code 3]\n\n<persisted-output>\nComplete tool result saved: " + ref} {
		if !strings.Contains(s.Text, want) {
			t.Fatalf("text lacks %q:\n%s", want, s.Text)
		}
	}
	if !utf8.ValidString(s.Text) || len(s.Text) > PreviewBytes+800 {
		t.Fatalf("valid %v len %d", utf8.ValidString(s.Text), len(s.Text))
	}
	huge := strings.Repeat("x", PersistLimit+10)
	if h := ShapeText("Shell", huge, "attachment:/n2/0"); len(h.Saved) != PersistLimit || !strings.Contains(h.Text, "Partial tool result saved") {
		t.Fatalf("saved %d", len(h.Saved))
	}
	u := UnsavedText("Shell", text, UnsavedNoWorld)
	if !strings.HasSuffix(u, "[Output exceeds the inline limit. Not saved: "+UnsavedNoWorld+
		". Remaining content is unavailable; retry with a narrower request.]") || !strings.Contains(u, "[exit code 3]") {
		t.Fatalf("unsaved %q", u)
	}
}

func TestPreviewUTF8(t *testing.T) {
	s := strings.Repeat("中", 10) // 3 bytes each
	for n := 0; n <= len(s)+1; n++ {
		p := Preview(s, n)
		if len(p) > n || !utf8.ValidString(p) {
			t.Fatalf("Preview(%d) = %q", n, p)
		}
	}
}

func TestYieldDue(t *testing.T) {
	y := tool.Traits{Yieldable: tool.Yes}
	n := tool.Traits{Yieldable: tool.No}
	for _, tc := range []struct {
		name           string
		traits         tool.Traits
		elapsed, after time.Duration
		now, want      bool
	}{
		{"not yieldable ignores now", n, time.Hour, time.Second, true, false},
		{"now", y, 0, 0, true, true},
		{"zero after never", y, time.Hour, 0, false, false},
		{"before after", y, time.Second, 2 * time.Second, false, false},
		{"at after", y, 2 * time.Second, 2 * time.Second, false, true},
	} {
		if got := YieldDue(tc.traits, tc.elapsed, tc.after, tc.now); got != tc.want {
			t.Errorf("%s: YieldDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHandleRoundTrip(t *testing.T) {
	h := AwaitHandle{Tool: "exec_command", Provider: "docker", RefHandle: "c1@2", StartKey: "sh-x1"}
	got, err := DecodeHandle(EncodeHandle(h))
	if err != nil || got != h {
		t.Fatalf("DecodeHandle = %+v, %v", got, err)
	}
	// A call running in its process's memory has no World to name.
	local := AwaitHandle{Tool: "WebFetch", Local: true}
	if got, err := DecodeHandle(EncodeHandle(local)); err != nil || got != local {
		t.Fatalf("DecodeHandle(local) = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "{", `{"v":2,"tool":"a","provider":"p","start_key":"k"}`, `{"v":1,"tool":"a"}`,
		`{"v":1,"local":true}`} {
		if _, err := DecodeHandle([]byte(bad)); !errors.Is(err, ErrBadHandle) {
			t.Errorf("DecodeHandle(%q) = %v, want ErrBadHandle", bad, err)
		}
	}
}

func TestBackgroundDeferred(t *testing.T) {
	h := AwaitHandle{Tool: "exec_command", Provider: "p", StartKey: "k"}
	d, receipt := BackgroundDeferred("x9", tool.Pos{Path: "p", Round: 2}, h, Moved)
	if d.Kind != tool.DeferBackground || d.Exec != "x9" || d.Pos.Round != 2 {
		t.Fatalf("Deferred = %+v", d)
	}
	if got, err := DecodeHandle(d.Handle); err != nil || got != h {
		t.Fatalf("handle = %+v, %v", got, err)
	}
	if receipt != Receipt(Moved, "x9", AutoBackgroundAfter) {
		t.Fatalf("receipt %q", receipt)
	}
}

// The three receipts are the old texts word for word, and none points at
// a tool that takes input (old TestBackgroundReceipts, TestCopyMatchesBaseline).
func TestBackgroundReceipts(t *testing.T) {
	for how, want := range map[BgEntry]string{
		Started:   "Task started in background with ID: id. You will be notified when it completes. Use TaskStop to cancel.",
		Moved:     "Task was moved to the background (ID: id). You will be notified when it completes. Use TaskStop to cancel.",
		AutoMoved: "Task was moved to the background after running for over 2 minutes (ID: id). You will be notified when it completes. Use TaskStop to cancel.",
	} {
		if got := Receipt(how, "id", AutoBackgroundAfter); got != want {
			t.Errorf("Receipt(%d) = %q; want %q", how, got, want)
		}
	}
}

// Port of output_storage_test.go upstream-truncated (910e189
// output_storage.go:170): a result a tool already cut is saved but marked
// partial, whichever tool cut it.
func TestShapeTextUpstreamCut(t *testing.T) {
	body := strings.Repeat("line\n", ResultLimit/4)
	for _, tc := range []struct {
		name, text string
		partial    bool
	}{
		{"whole", body, false},
		{"web", body + "\n[the page was cut at its size limit]", true},
		{"glob", GlobText([]string{body}, true), true},
		{"grep", body + GrepTruncatedNote, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ShapeText("Shell", tc.text, "attachment:/n1/0")
			if s.Saved != tc.text {
				t.Fatalf("saved %d of %d bytes", len(s.Saved), len(tc.text))
			}
			if got := strings.Contains(s.Text, "Partial tool result saved"); got != tc.partial {
				t.Fatalf("partial = %v, want %v", got, tc.partial)
			}
		})
	}
}

// The automatic handoff must tell the model when to expect a result.
func TestAutoBackgroundNote(t *testing.T) {
	const want = "Task was moved to the background after running for over 2 minutes (ID: job). You will be notified when it completes. Use TaskStop to cancel."
	if got := Receipt(AutoMoved, "job", AutoBackgroundAfter); got != want {
		t.Fatalf("automatic handoff = %q, want %q", got, want)
	}
}
