package loop

import "testing"

func TestSnapshotDelta(t *testing.T) {
	cases := []struct {
		name, shown, snapshot, want string
		ok                          bool
	}{
		{"empty shown takes the snapshot", "", "ab", "ab", true},
		{"snapshot extends shown", "ab", "abcd", "cd", true},
		{"same snapshot adds nothing", "ab", "ab", "", true},
		{"empty snapshot is aligned", "ab", "", "", true},
		{"diverged snapshot", "ab", "xy", "", false},
		{"shorter snapshot", "abc", "ab", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := SnapshotDelta(c.shown, c.snapshot)
			if got != c.want || ok != c.ok {
				t.Fatalf("SnapshotDelta(%q, %q) = (%q, %v), want (%q, %v)", c.shown, c.snapshot, got, ok, c.want, c.ok)
			}
		})
	}
}
