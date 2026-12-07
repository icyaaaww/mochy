package domain

import (
	"strings"
	"testing"
)

func TestUnifiedDiffUniformFormat(t *testing.T) {
	if got := UnifiedDiff("global/summary.md", "a\nb\n", "a\r\nb\r\n"); got != "" {
		t.Fatalf("identical normalized text returned diff: %q", got)
	}
	if got := UnifiedDiff("global/summary.md", "a\nb", "a\nb\n"); got != "" {
		t.Fatalf("trailing-newline-only change returned diff: %q", got)
	}
	if got := UnifiedDiff("global/summary.md", "a\nb\n", "a\nb\n\n"); got != "" {
		t.Fatalf("extra trailing newline returned diff: %q", got)
	}
	before := "## Active Cards\n- [A](global/cards/a.md) — Lives in Paris\n- [B](global/cards/b.md) — Uses Go\n"
	after := "## Active Cards\n- [A](global/cards/a.md) — Lives in Berlin\n- [B](global/cards/b.md) — Uses Go\n- Prefers tea\n"
	diff := UnifiedDiff("global/summary.md", before, after)
	for _, want := range []string{
		"--- a/global/summary.md",
		"+++ b/global/summary.md",
		"@@ -1,3 +1,4 @@",
		"-- [A](global/cards/a.md) — Lives in Paris",
		"+- [A](global/cards/a.md) — Lives in Berlin",
		"+- Prefers tea",
	} {
		if !strings.Contains(diff, want) {
			t.Fatalf("UnifiedDiff missing %q:\n%s", want, diff)
		}
	}

	// Large complete rewrite uses the exact same unified diff format (no branching).
	var bigBefore, bigAfter strings.Builder
	for i := range 60 {
		bigBefore.WriteString(strings.Repeat("a", 10))
		bigBefore.WriteByte(byte('0' + i%10))
		bigBefore.WriteByte('\n')
		bigAfter.WriteString(strings.Repeat("b", 10))
		bigAfter.WriteByte(byte('0' + i%10))
		bigAfter.WriteByte('\n')
	}
	bigDiff := UnifiedDiff("global/summary.md", bigBefore.String(), bigAfter.String())
	if !strings.HasPrefix(bigDiff, "--- a/global/summary.md\n+++ b/global/summary.md\n@@ ") {
		t.Fatalf("large rewrite did not produce unified diff:\n%s", bigDiff)
	}
}
