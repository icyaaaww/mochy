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
	// SuspectRetries is the fixed silent-probe retry count for a suspect
	// channel (one whose retries were spent or that the user skipped within
	// SuspectWindow), where trying it in full again would only lose time:
	// one quick retry (two requests in all).
	SuspectRetries = 1
	// FastRetries is the fixed silent fast-fail retry count for a cold
	// channel with a healthy alternative or for an upstream refusal class
	// (auth, quota, bad_request, content_filtered): two quick retries
	// (three requests in all, ~1.5s backoff).
	FastRetries = 2
	// SuspectWindow is how long a suspect channel stays under probing for
	// its owner; each spent probe or manual skip renews it, a served call
	// ends it.
	SuspectWindow = 30 * time.Minute
)

type AttemptLimits struct {
	FirstFrameTimeout time.Duration `yaml:"first_frame_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
}

type RetryPolicy struct {
	AttemptLimits `yaml:",inline"`
	MaxRetries    int           `yaml:"max_retries"`
	InitialDelay  time.Duration `yaml:"initial_delay"`
	MaxDelay      time.Duration `yaml:"max_delay"`
	JitterRatio   float64       `yaml:"jitter_ratio"`
	SuspectWindow time.Duration `yaml:"suspect_window"`
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxRetries: MaxRetries, InitialDelay: 500 * time.Millisecond, MaxDelay: 32 * time.Second, JitterRatio: .25, SuspectWindow: SuspectWindow}
}
func (p RetryPolicy) Validate() error {
	if p.MaxRetries < 0 || p.InitialDelay < 0 || p.MaxDelay < p.InitialDelay || p.SuspectWindow < 0 || p.JitterRatio < 0 || p.JitterRatio > 1 || math.IsNaN(p.JitterRatio) || p.FirstFrameTimeout < 0 || p.IdleTimeout < 0 {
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
func (p RetryPolicy) Budget(probing, cold bool) int {
	if probing {
		return min(SuspectRetries, p.MaxRetries)
	}
	if cold {
		return min(FastRetries, p.MaxRetries)
	}
	return p.MaxRetries
}
