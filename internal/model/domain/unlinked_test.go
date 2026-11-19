package domain

import (
	"errors"
	"slices"
	"testing"
)

func set(t *testing.T, fs ...Format) FormatSet {
	t.Helper()
	s, err := NewFormatSet(fs)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Old cascadeBindingFormats: a binding keeps the formats its channel still
// lists, else the channel's first one; all formats (zero) stays all.
func TestNarrowFormats(t *testing.T) {
	tests := []struct {
		name    string
		binding FormatSet
		channel []Format
		want    FormatSet
	}{
		{"kept", set(t, FormatOpenAI, FormatAnthropic), []Format{FormatOpenAI, FormatAnthropic}, set(t, FormatOpenAI, FormatAnthropic)},
		{"narrowed", set(t, FormatOpenAI, FormatAnthropic), []Format{FormatOpenAI}, set(t, FormatOpenAI)},
		{"none left", set(t, FormatAnthropic), []Format{FormatGoogle, FormatOpenAI}, set(t, FormatGoogle)},
		{"widened", set(t, FormatOpenAI), []Format{FormatOpenAI, FormatAnthropic}, set(t, FormatOpenAI)},
		{"all stays all", 0, []Format{FormatOpenAI}, 0},
	}
	for _, tt := range tests {
		if got := NarrowFormats(tt.binding, tt.channel); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got.Formats(), tt.want.Formats())
		}
	}
}

// Main #154: a channel keeps upstream ids of no catalog model; one id once,
// sorted; narrowing the channel's formats narrows theirs.
func TestChannelUnlinked(t *testing.T) {
	c, err := NewChannel("ch1", alice, "n", "https://h", FormatOpenAI, server, sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetFormats([]Format{FormatOpenAI, FormatAnthropic}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []UnlinkedBinding{{"vendor/x", set(t, FormatAnthropic)}, {"a-id", 0}} {
		if err := c.AddUnlinked(b); err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		name string
		err  error
	}{
		{"duplicate", c.AddUnlinked(UnlinkedBinding{Upstream: "vendor/x"})},
		{"empty", c.AddUnlinked(UnlinkedBinding{})},
		{"set missing", c.SetUnlinkedFormats("nope", 0)},
		{"remove missing", c.RemoveUnlinked("nope")},
	}
	for _, s := range steps {
		want := map[string]error{"duplicate": ErrDuplicateBinding, "empty": ErrInvalidUpstream}[s.name]
		if want == nil {
			want = ErrBindingNotFound
		}
		if !errors.Is(s.err, want) {
			t.Errorf("%s: %v, want %v", s.name, s.err, want)
		}
	}
	if err := c.SetFormats([]Format{FormatOpenAI}); err != nil {
		t.Fatal(err)
	}
	want := []UnlinkedBinding{{"a-id", 0}, {"vendor/x", set(t, FormatOpenAI)}}
	if got := c.Unlinked(); !slices.Equal(got, want) {
		t.Fatalf("unlinked %v, want %v", got, want)
	}
	if _, ok := c.Events()[len(c.Events())-1].(FormatsSet); !ok {
		t.Fatalf("last event %T, want FormatsSet", c.Events()[len(c.Events())-1])
	}
	if err := c.RemoveUnlinked("a-id"); err != nil || len(RestoreChannel(c.Snapshot()).Unlinked()) != 1 {
		t.Fatalf("remove: %v %v", err, c.Unlinked())
	}
}
