package domain

import (
	"fmt"
	"strings"
	"testing"
)

func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	return b.String()
}

// The changes an external change notice shows are the old bounded diff's,
// byte for byte (910e189 edit_util.go:893-913; the expected texts are its
// output): 3 lines of context, runs merged when their context touches, and
// a short line instead of a diff that is empty, too large or too long.
func TestChangedNotice(t *testing.T) {
	const head = FileChangedNote + " Here are the changes:\n"
	l20 := numbered(1, 20)
	l10 := numbered(1, 10)
	long := func(c string) string { return strings.Repeat(strings.Repeat(c, 20)+"\n", 400) }
	big := strings.Repeat("x", DiffInputLimit+1)
	tests := []struct {
		name          string
		seen, content string
		want          string
	}{
		{"one hunk", "target\nother\n", "target\nTHIRD PARTY\n",
			head + "@@ -1,2 +1,2 @@\n target\n-other\n+THIRD PARTY"},
		{"two hunks", l20, strings.Replace(strings.Replace(l20, "l2\n", "L2\n", 1), "l18\n", "", 1),
			head + "@@ -1,5 +1,5 @@\n l1\n-l2\n+L2\n l3\n l4\n l5\n@@ -15,6 +15,5 @@\n l15\n l16\n l17\n-l18\n l19\n l20"},
		{"touching context merges", l10, strings.Replace(strings.Replace(l10, "l3\n", "X\n", 1), "l8\n", "Y\n", 1),
			head + "@@ -1,10 +1,10 @@\n l1\n l2\n-l3\n+X\n l4\n l5\n l6\n l7\n-l8\n+Y\n l9\n l10"},
		{"from empty", "", "new\n", head + "@@ -1,0 +1,1 @@\n+new"},
		{"final newline only", "a\nb", "a\nb\n", head + "[Only the final newline changed.]"},
		{"too many line pairs", strings.Repeat("a\n", 600), strings.Repeat("b\n", 600),
			head + "[Diff too large to show. Use Read to inspect the current file.]"},
		{"too many bytes together", strings.Repeat("a", DiffInputLimit/2), strings.Repeat("b", DiffInputLimit/2+1),
			head + "[Diff too large to show. Use Read to inspect the current file.]"},
		{"seen text too large to keep", big, "small\n",
			head + "[Diff too large to show. Use Read to inspect the current file.]"},
		{"equal texts", "same\n", "same\n", ""},
		{"equal large texts", big, big, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen := Seen(tt.seen)
			if got := ChangedNotice(&seen, tt.content); got != tt.want {
				t.Fatalf("notice\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
	t.Run("long diff is cut", func(t *testing.T) {
		seen := Seen(long("a"))
		got := ChangedNotice(&seen, long("b"))
		const tail = "\n-aaaaaaaaaaaaaaaaa\n[Diff preview truncated. Use Read to inspect the current file.]"
		if len(got) != len(head)+6064 || !strings.HasSuffix(got, tail) {
			t.Fatalf("len %d, tail %q", len(got)-len(head), got[max(0, len(got)-120):])
		}
	})
	t.Run("unknown text", func(t *testing.T) {
		if got := ChangedNotice(nil, "x"); got != FileChangedNote+" "+ChangesNotShown {
			t.Fatalf("notice %q", got)
		}
	})
	if s := Seen(big); s.Text != "" {
		t.Errorf("a text over DiffInputLimit is kept (%d bytes)", len(s.Text))
	}
}
