package domain

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

const (
	// MaxRetries is how often one model call is retried on its channel
	// before the channel is given up: eleven requests in all. The curve is
	// Claude Code 2.1.296's (old internal/biz/model_retry.go).
	MaxRetries = 10
	// SuspectRetries is a suspect channel's retries: one whose retries were
	// all spent within SuspectWindow, where trying it in full again would
	// only lose time. Two requests in all.
	SuspectRetries = 1
	// SuspectWindow is how long a channel whose retries were spent stays
	// suspect for its owner; each spent probe renews it, a served call ends
	// it.
	SuspectWindow = 30 * time.Minute
)

type AttemptLimits struct {
	FirstFrameTimeout time.Duration `yaml:"first_frame_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
}

type RetryPolicy struct {
	AttemptLimits  `yaml:",inline"`
	MaxRetries     int           `yaml:"max_retries"`
	InitialDelay   time.Duration `yaml:"initial_delay"`
	MaxDelay       time.Duration `yaml:"max_delay"`
	JitterRatio    float64       `yaml:"jitter_ratio"`
	SuspectRetries int           `yaml:"suspect_retries"`
	SuspectWindow  time.Duration `yaml:"suspect_window"`
	MaxElapsed     time.Duration `yaml:"max_elapsed"`
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxRetries: MaxRetries, InitialDelay: 500 * time.Millisecond, MaxDelay: 32 * time.Second, JitterRatio: .25, SuspectRetries: SuspectRetries, SuspectWindow: SuspectWindow}
}
func (p RetryPolicy) Validate() error {
	if p.MaxRetries < 0 || p.SuspectRetries < 0 || p.InitialDelay < 0 || p.MaxDelay < p.InitialDelay || p.SuspectWindow < 0 || p.JitterRatio < 0 || p.JitterRatio > 1 || math.IsNaN(p.JitterRatio) || p.MaxElapsed < 0 || p.FirstFrameTimeout < 0 || p.IdleTimeout < 0 {
		return fmt.Errorf("invalid channel retry policy")
	}
	return nil
}
func (p RetryPolicy) Delay(n int) time.Duration {
	d := p.InitialDelay
	for ; n > 1 && d > 0 && d < p.MaxDelay; n-- {
		d += min(d, p.MaxDelay-d)
	}
	j := min(float64(math.MaxInt64-d), float64(d)*p.JitterRatio)
	return d + time.Duration(rand.Float64()*j)
}
func (p RetryPolicy) Budget(marked, healthyLeft, chosen bool) int {
	if marked && healthyLeft && !chosen {
		return min(p.SuspectRetries, p.MaxRetries)
	}
	return p.MaxRetries
}
