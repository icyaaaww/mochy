package domain

import (
	"errors"
	"testing"
)

func TestRestoreRoundTrip(t *testing.T) {
	r := begun(t)
	if _, _, err := r.Interrupt(validAttr().AttemptID, t0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Finish(Finish{OutcomeCompleted, TokenUsage{Known: true, Output: 4}}, t0); err != nil {
		t.Fatal(err)
	}
	got, err := Restore(r.Snapshot())
	if err != nil || got.Snapshot() != r.Snapshot() {
		t.Fatalf("Restore = %+v, %v", got, err)
	}
}

func TestRestoreRejects(t *testing.T) {
	base := begun(t).Snapshot()
	tests := []struct {
		name string
		edit func(*Snapshot)
		err  error
	}{
		{"no id", func(s *Snapshot) { s.ID = "" }, ErrInvalidAttribution},
		{"bad attribution", func(s *Snapshot) { s.Attribution.Owner = "" }, ErrInvalidAttribution},
		{"unknown status", func(s *Snapshot) { s.Status = "gone" }, ErrInvalidUsage},
		{"open with usage", func(s *Snapshot) { s.Usage = TokenUsage{Known: true} }, ErrInvalidUsage},
		{"interrupted late", func(s *Snapshot) { s.Status, s.Late = StatusInterrupted, true }, ErrInvalidUsage},
		{"negative usage", func(s *Snapshot) {
			s.Status, s.Usage = StatusCompleted, TokenUsage{Known: true, Input: -1}
		}, ErrInvalidUsage},
	}
	for _, tt := range tests {
		s := base
		tt.edit(&s)
		if _, err := Restore(s); !errors.Is(err, tt.err) {
			t.Errorf("%s: Restore = %v, want %v", tt.name, err, tt.err)
		}
	}
}
