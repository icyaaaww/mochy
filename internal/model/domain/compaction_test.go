package domain

import (
	"errors"
	"testing"
)

func TestAutoCompactionThreshold(t *testing.T) {
	cases := []struct {
		name      string
		window    int
		maxOutput int
		want      int
	}{
		{"unknown zero", 0, 0, 0},
		{"negative window", -100, 0, 0},
		{"tiny below prompt", 1_500, 0, 0},
		{"32K", 32_000, 0, 22_000},
		{"64K", 64_000, 0, 46_000},
		{"128K", 128_000, 0, 102_000},
		{"200K", 200_000, 0, 160_000},
		{"256K", 256_000, 0, 195_000},
		{"500K", 500_000, 0, 310_000},
		{"1M", 1_000_000, 0, 450_000},
		{"2M", 2_000_000, 0, 580_000},
		{"small max_output raises headroom slightly", 32_000, 4_000, 26_000},
		{"huge max_output capped by 25% window", 32_000, 500_000, 22_000},
		{"huge max_output on 128K capped by 24K", 128_000, 500_000, 102_000},
		{"negative max_output ignored", 128_000, -10, 102_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AutoCompactionThreshold(tc.window, tc.maxOutput); got != tc.want {
				t.Fatalf("AutoCompactionThreshold(%d, %d) = %d, want %d", tc.window, tc.maxOutput, got, tc.want)
			}
		})
	}
}

func TestCompactionThresholdResolveAndValidate(t *testing.T) {
	if err := ValidateCompactionThreshold(0, 1_000_000); err != nil {
		t.Fatalf("auto validate: %v", err)
	}
	if got := ResolveCompactionThreshold(0, 1_000_000, 0); got != 450_000 {
		t.Fatalf("auto resolve 1M = %d, want 450000", got)
	}
	if got := ResolveCompactionThreshold(0, 0, 0); got != 0 {
		t.Fatalf("auto resolve unknown = %d, want 0", got)
	}

	if err := ValidateCompactionThreshold(180_000, 200_000); err != nil {
		t.Fatalf("custom within window: %v", err)
	}
	if err := ValidateCompactionThreshold(180_000, 0); err != nil {
		t.Fatalf("custom with unknown window should be allowed: %v", err)
	}
	if err := ValidateCompactionThreshold(180_000, 128_000); !errors.Is(err, ErrInvalidCompactionThreshold) {
		t.Fatalf("custom > window = %v, want ErrInvalidCompactionThreshold", err)
	}
	if got := ResolveCompactionThreshold(180_000, 128_000, 0); got != 128_000 {
		t.Fatalf("custom resolve clamped to window = %d, want 128000", got)
	}
	if err := ValidateCompactionThreshold(-1, 0); !errors.Is(err, ErrInvalidCompactionThreshold) {
		t.Fatalf("negative validate = %v, want ErrInvalidCompactionThreshold", err)
	}
}
