package domain

import "testing"

// The usage summary's estimate is total tokens at the model's rough rate,
// a model the table lacks at the default; it is no bill.
func TestEstimateUSD(t *testing.T) {
	for _, c := range []struct {
		model string
		total int64
		want  float64
	}{
		{"gpt-5.5", 2_000_000, 20},
		{"claude-haiku-5-5", 1_000_000, 0.3},
		{"unknown-model", 500_000, 1},
		{"gpt-5.5", 0, 0},
	} {
		if got := EstimateUSD(c.model, c.total); got != c.want {
			t.Errorf("%s %d: %v, want %v", c.model, c.total, got, c.want)
		}
	}
}
