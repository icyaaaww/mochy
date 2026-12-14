package wire

import (
	"slices"
	"testing"
)

func TestPrefWatchIncludesEverySwitch(t *testing.T) {
	t.Parallel()
	got := slices.Clone(prefTopics)
	slices.Sort(got)
	if !slices.Equal(got, []string{"capture", "memory", "model"}) {
		t.Fatalf("wired preference topics = %v", got)
	}
}
