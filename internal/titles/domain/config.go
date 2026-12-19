// Package domain holds the pure rules for session title summarization:
// cadence, prompt construction, output parsing, and sanitization.
package domain

import (
	"errors"
	"fmt"
	"strings"

	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// KindSummarize is the durable work kind for background session title
// summarization and progressive re-evaluation.
const KindSummarize workdomain.KindName = "titles.summarize"

// MaxTitleRunes bounds a generated or tool-supplied session title.
const MaxTitleRunes = 60

// ErrInvalidEnabled reports an unrecognized title-summary toggle value.
var ErrInvalidEnabled = errors.New("titles: invalid title-summary value (want on or off)")

// Config controls deployment-level background session title summarization.
type Config struct {
	Enabled bool
}

// DefaultConfig returns the default deployment configuration (enabled).
func DefaultConfig() Config {
	return Config{Enabled: true}
}

// ParseEnabled parses a CLI flag or environment override ("", "on"/"true"/"1"
// -> true; "off"/"false"/"0" -> false).
func ParseEnabled(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "on", "true", "1":
		return true, nil
	case "off", "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("%w: %q", ErrInvalidEnabled, raw)
	}
}
