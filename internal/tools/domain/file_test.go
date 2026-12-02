package domain

import "testing"

func TestSpaceGlob(t *testing.T) {
	for _, tc := range []struct {
		pattern  string
		dir, rel string
		ok, err  bool
	}{
		{"*.md", "", "", false, false},
		{"/abs/dir/*.md", "", "", false, false},
		{"files://a/*.md", "", "", false, false},
		{"space://a/*.md", "", "", false, false},
		{"space:/", "", "", true, false},
		{"space:/*.md", "", "*.md", true, false},
		{"Space:/**/*.md", "", "**/*.md", true, false},
		{"space:/a.md", "", "a.md", true, false},
		{"space:/.agents/memories/**/*.md", ".agents/memories", "**/*.md", true, false},
		{"space:/.agents/memories/summary.md", ".agents/memories", "summary.md", true, false},
		{"space:/sections/{a,b}/*.md", "sections", "{a,b}/*.md", true, false},
		{"space:/dir/", "dir", "", true, false},
		{"space:/c%23100/*.md", "c#100", "*.md", true, false},
		{"space:/a/../b/*.md", "", "", true, true},
		{"space:/a#b/*.md", "", "", true, true},
	} {
		dir, rel, ok, err := SpaceGlob(tc.pattern)
		if dir != tc.dir || rel != tc.rel || ok != tc.ok || (err != nil) != tc.err {
			t.Errorf("SpaceGlob(%q) = (%q, %q, %v, %v), want (%q, %q, %v, err %v)",
				tc.pattern, dir, rel, ok, err, tc.dir, tc.rel, tc.ok, tc.err)
		}
	}
}
