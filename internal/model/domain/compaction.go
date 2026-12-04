package domain

import "fmt"

// Constants for the automatic compaction threshold formula:
//
//	T_auto(W) = min(floor(0.85*W), W - CompactionPromptTokens - O_reserve, floor(W*C_max/(W+C_max)))
//
// where O_reserve = min(maxOutput, CompactionOutputReserveMax, floor(0.25*W))
// (skipping maxOutput when unknown/<= 0).
const (
	CompactionPromptTokens     = 2_000
	CompactionOutputReserveMax = 24_000
	CompactionCeiling          = 820_000
)

// ValidateCompactionThreshold checks a per-model compaction threshold override
// against the model's known context window (0 means unknown). 0 means automatic
// (always valid); negative values are invalid; a positive override cannot
// exceed a known context window.
func ValidateCompactionThreshold(threshold, window int) error {
	if threshold < 0 {
		return fmt.Errorf("%w: %d", ErrInvalidCompactionThreshold, threshold)
	}
	if threshold > 0 && window > 0 && threshold > window {
		return fmt.Errorf("%w: %d exceeds context window %d", ErrInvalidCompactionThreshold, threshold, window)
	}
	return nil
}

// ResolveCompactionThreshold computes the effective proactive compaction
// threshold in tokens. A positive custom value is used directly (clamped to a
// known window); 0 follows AutoCompactionThreshold(window, maxOutput). 0 output
// means window is unknown and proactive compaction degrades to passive overflow.
func ResolveCompactionThreshold(custom, window, maxOutput int) int {
	if custom > 0 {
		if window > 0 && custom > window {
			return window
		}
		return custom
	}
	return AutoCompactionThreshold(window, maxOutput)
}

// AutoCompactionThreshold computes the automatic proactive compaction threshold
// for a model with real context window w (0 when unknown) and optional probed
// maxOutput (0 when unknown). Values are rounded down to 1K (or 5K for large
// windows yielding >= 300K) to produce clean display and prefill figures.
func AutoCompactionThreshold(w, maxOutput int) int {
	if w <= 0 {
		return 0
	}
	w64 := int64(w)
	ratio := (w64 * 85) / 100

	reserve := min(int64(CompactionOutputReserveMax), w64/4)
	if maxOutput > 0 && int64(maxOutput) < reserve {
		reserve = int64(maxOutput)
	}
	headroom := w64 - int64(CompactionPromptTokens) - reserve

	harmonic := (w64 * int64(CompactionCeiling)) / (w64 + int64(CompactionCeiling))

	raw := min(ratio, headroom, harmonic)
	if raw <= 0 {
		return 0
	}
	switch {
	case raw >= 300_000:
		raw = (raw / 5_000) * 5_000
	case raw >= 1_000:
		raw = (raw / 1_000) * 1_000
	}
	return int(raw)
}
