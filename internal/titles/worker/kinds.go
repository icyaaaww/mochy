// Package worker registers the titles background work kind.
package worker

import (
	"time"

	"github.com/mochyai/mochy/internal/titles/app"
	"github.com/mochyai/mochy/internal/titles/domain"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

const summarizeConcurrency = 4

var summarizeSpec = workdomain.KindSpec{
	MaxAttempts: 2,
	Timeout:     45 * time.Second,
	Retention:   10 * time.Minute,
	Backoff:     workdomain.BackoffPolicy{Base: 2 * time.Second, Cap: 15 * time.Second},
}

// Kinds registers titles.summarize on svc.
func Kinds(svc *app.Service) []workapp.KindReg {
	return []workapp.KindReg{
		{
			Name:          domain.KindSummarize,
			Spec:          summarizeSpec,
			MaxConcurrent: summarizeConcurrency,
			Handler:       workapp.HandlerFunc(svc.Summarize),
		},
	}
}
