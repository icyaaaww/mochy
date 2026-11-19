package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

var (
	errFinal = errors.New("final")
	errOther = errors.New("other")
)

// TestFail: a lost lease yields, so the new holder's attempt stands;
// every other error is a failure, retryable unless final says it is not or
// the database refused the data.
func TestFail(t *testing.T) {
	final := func(err error) bool { return errors.Is(err, errFinal) }
	for _, c := range []struct {
		name  string
		err   error
		final func(error) bool
		want  domain.Outcome
	}{
		{"lease lost", fmt.Errorf("x: %w", store.ErrLeaseLost), final, domain.Outcome{Kind: domain.OutcomeYielded}},
		{"final", fmt.Errorf("x: %w", errFinal), final, domain.Outcome{Kind: domain.OutcomeFailed, Class: "error"}},
		{"retryable", errOther, final, domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true, Class: "error"}},
		{"rejected row", fmt.Errorf("x: %w", store.ErrRejected), final, domain.Outcome{Kind: domain.OutcomeFailed, Class: "error"}},
		{"rejected row, no final test", fmt.Errorf("x: %w", store.ErrRejected), nil, domain.Outcome{Kind: domain.OutcomeFailed, Class: "error"}},
		{"no final test", errOther, nil, domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true, Class: "error"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Fail(c.err, c.final); got != c.want {
				t.Errorf("Fail = %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestHandlerFunc: a plain function is a Handler.
func TestHandlerFunc(t *testing.T) {
	var h Handler = HandlerFunc(func(context.Context, AttemptInput) domain.Outcome {
		return domain.Outcome{Kind: domain.OutcomeParked}
	})
	if got := h.Handle(context.Background(), AttemptInput{}); got.Kind != domain.OutcomeParked {
		t.Fatalf("Handle = %+v", got)
	}
}
