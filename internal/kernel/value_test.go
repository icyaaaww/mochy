package kernel

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCursorCompare(t *testing.T) {
	tests := []struct {
		name string
		a, b Cursor
		want int
	}{
		{"equal", Cursor{1, 5}, Cursor{1, 5}, 0},
		{"zero equal", Cursor{}, Cursor{}, 0},
		{"offset less", Cursor{1, 4}, Cursor{1, 5}, -1},
		{"offset greater", Cursor{1, 6}, Cursor{1, 5}, 1},
		{"gen dominates offset", Cursor{1, 100}, Cursor{2, 0}, -1},
		{"higher gen greater", Cursor{3, 0}, Cursor{2, 100}, 1},
		{"extremes do not overflow", Cursor{-1 << 63, 0}, Cursor{1<<63 - 1, 0}, -1},
	}
	for _, tt := range tests {
		if got := tt.a.Compare(tt.b); got != tt.want {
			t.Errorf("%s: %v.Compare(%v) = %d, want %d", tt.name, tt.a, tt.b, got, tt.want)
		}
		if got := tt.b.Compare(tt.a); got != -tt.want {
			t.Errorf("%s: reverse = %d, want %d", tt.name, got, -tt.want)
		}
	}
}

func TestSecret(t *testing.T) {
	const plain = "sk-very-secret"
	s := NewSecret(plain)
	if got := s.Reveal(); got != plain {
		t.Fatalf("Reveal = %q, want %q", got, plain)
	}
	if got := (Secret{}).Reveal(); got != "" {
		t.Fatalf("zero Reveal = %q, want empty", got)
	}
	holder := struct{ Key Secret }{s}
	js, err := json.Marshal(holder)
	if err != nil {
		t.Fatal(err)
	}
	outputs := []string{
		fmt.Sprint(s), fmt.Sprintf("%v", s), fmt.Sprintf("%+v", s),
		fmt.Sprintf("%#v", s), fmt.Sprintf("%#v", holder), fmt.Sprintf("%+v", holder),
		string(js),
	}
	for _, out := range outputs {
		if strings.Contains(out, plain) {
			t.Errorf("plaintext leaked in %q", out)
		}
	}
}

func TestLeaseRefSource(t *testing.T) {
	want := LeaseRef{Key: "exec:e1", Gen: 3}
	var src LeaseSource = want
	got, err := src.CurrentLease(t.Context())
	if err != nil || got != want {
		t.Fatalf("CurrentLease = (%v, %v), want %v", got, err, want)
	}
}

func TestParseThinkingLevel(t *testing.T) {
	for _, l := range ThinkingLevels {
		if got, err := ParseThinkingLevel(string(l)); err != nil || got != l {
			t.Errorf("ParseThinkingLevel(%q) = %q, %v", l, got, err)
		}
	}
	// Old thinking.Parse: auto and any ladder word are kept as they are.
	for _, in := range []string{"auto", "minimal", "fast", "deep-2", "a_b", strings.Repeat("x", 20)} {
		if got, err := ParseThinkingLevel(in); err != nil || string(got) != in {
			t.Errorf("ParseThinkingLevel(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "HIGH", "medium ", "very deep", "7.5", strings.Repeat("x", 21)} {
		if got, err := ParseThinkingLevel(in); !errors.Is(err, ErrInvalidThinkingLevel) || got != "" {
			t.Errorf("ParseThinkingLevel(%q) = %q, %v; want ErrInvalidThinkingLevel", in, got, err)
		}
	}
}

func TestThinkingRank(t *testing.T) {
	want := []ThinkingLevel{ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXhigh, ThinkingMax}
	for i, l := range want {
		if got := l.Rank(); got != i {
			t.Errorf("%q.Rank() = %d, want %d", l, got, i)
		}
	}
	for _, l := range []ThinkingLevel{"", ThinkingAuto, "fast"} {
		if got := l.Rank(); got != -1 {
			t.Errorf("%q.Rank() = %d, want -1", l, got)
		}
	}
}
