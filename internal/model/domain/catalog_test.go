package domain

import (
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

var thinkingCaps = Capabilities{
	Modalities: Modalities{In: []Modality{ModalityText, ModalityImage}, Out: []Modality{ModalityText}},
	Thinking:   ThinkingSupport{Levels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh}, Default: kernel.ThinkingHigh},
	Limits:     Limits{ContextWindow: 1000, MaxOutput: 100},
}

func TestCapabilitiesValidate(t *testing.T) {
	mod := func(f func(*Capabilities)) Capabilities {
		c := thinkingCaps.clone()
		f(&c)
		return c
	}
	cases := []struct {
		name string
		caps Capabilities
		ok   bool
	}{
		{"ok", thinkingCaps, true},
		{"no text in", mod(func(c *Capabilities) { c.Modalities.In = []Modality{ModalityImage} }), false},
		{"bad modality", mod(func(c *Capabilities) { c.Modalities.Out = []Modality{"audio"} }), false},
		{"default missing", mod(func(c *Capabilities) { c.Thinking.Default = kernel.ThinkingLow }), false},
		{"follows family", mod(func(c *Capabilities) { c.Thinking = ThinkingSupport{} }), true},
		{"family ladder with default", mod(func(c *Capabilities) { c.Thinking = ThinkingSupport{Default: kernel.ThinkingHigh} }), false},
		{"user ladder without default", mod(func(c *Capabilities) { c.Thinking.Default = "" }), true},
		{"one level", mod(func(c *Capabilities) {
			c.Thinking = ThinkingSupport{Levels: []kernel.ThinkingLevel{kernel.ThinkingOff}}
		}), false},
		{"dup level", mod(func(c *Capabilities) { c.Thinking.Levels = append(c.Thinking.Levels, kernel.ThinkingHigh) }), false},
		{"off not first", mod(func(c *Capabilities) {
			c.Thinking.Levels = []kernel.ThinkingLevel{kernel.ThinkingHigh, kernel.ThinkingOff}
		}), false},
		{"unknown level", mod(func(c *Capabilities) { c.Thinking.Levels = []kernel.ThinkingLevel{"auto", kernel.ThinkingHigh} }), false},
		{"zero window allowed as unknown", mod(func(c *Capabilities) { c.Limits.ContextWindow = 0 }), true},
		{"zero output allowed as unknown", mod(func(c *Capabilities) { c.Limits.MaxOutput = 0 }), true},
		{"negative window", mod(func(c *Capabilities) { c.Limits.ContextWindow = -1 }), false},
		{"negative output", mod(func(c *Capabilities) { c.Limits.MaxOutput = -1 }), false},
		{"output over window", mod(func(c *Capabilities) { c.Limits.MaxOutput = 2000 }), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NewCatalogModel("m", alice, "n", c.caps)
			if c.ok != (err == nil) || (err != nil && !errors.Is(err, ErrInvalidCapabilities)) {
				t.Fatalf("err = %v, ok want %v", err, c.ok)
			}
		})
	}
}

// ResolveThinking (old Level.Within, main #13): unset is the default, a
// level on the ladder is itself, another the nearest one. Auto is kept for
// the protocol to encode; a word with nothing near sends nothing.
func TestResolveThinking(t *testing.T) {
	user := thinkingCaps.Thinking
	userNoDefault := ThinkingSupport{Levels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingLow}}
	glm := ThinkingSupport{Levels: []kernel.ThinkingLevel{kernel.ThinkingLow, kernel.ThinkingHigh, kernel.ThinkingMax}}
	cases := []struct {
		name string
		want kernel.ThinkingLevel
		t    ThinkingSupport
		got  kernel.ThinkingLevel
	}{
		{"unset is the default", "", user, kernel.ThinkingHigh},
		{"unset without default sends nothing", "", glm, ""},
		{"on the ladder", kernel.ThinkingOff, user, kernel.ThinkingOff},
		{"medium to the stronger neighbour", kernel.ThinkingMedium, glm, kernel.ThinkingHigh},
		{"off without off is the lightest", kernel.ThinkingOff, glm, kernel.ThinkingLow},
		{"above the top is the top", kernel.ThinkingHigh, userNoDefault, kernel.ThinkingLow},
		{"no ladder sends nothing", kernel.ThinkingHigh, ThinkingSupport{}, ""},
		// Old Level.Within: a word with nothing near is unset, not refused;
		// an agent saved with another model's word still runs.
		{"a word with nothing near", "ultra", glm, ""},
		{"auto overrides the default", kernel.ThinkingAuto, user, kernel.ThinkingAuto},
		{"auto without a ladder", kernel.ThinkingAuto, ThinkingSupport{}, kernel.ThinkingAuto},
		{"a user's word on its ladder", "fast", ThinkingSupport{Levels: []kernel.ThinkingLevel{"off", "fast", "deep"}}, "fast"},
		{"minimal to its neighbour", kernel.ThinkingMinimal, glm, kernel.ThinkingLow},
	}
	for _, c := range cases {
		if got := ResolveThinking(c.want, c.t); got != c.got {
			t.Errorf("%s: = %q, want %q", c.name, got, c.got)
		}
	}
}

func TestCatalogBindings(t *testing.T) {
	m, err := NewCatalogModel("m", alice, "n", thinkingCaps)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Bind(ModelBinding{Channel: "a", Upstream: "gpt"}, SystemScope()); !errors.Is(err, ErrScopeMismatch) {
		t.Fatalf("cross-scope bind: %v", err)
	}
	if err := m.Bind(ModelBinding{Channel: "a", Upstream: "gpt"}, OwnerScope("bob")); !errors.Is(err, ErrScopeMismatch) {
		t.Fatalf("other owner bind: %v", err)
	}
	if err := m.Bind(ModelBinding{Channel: "a"}, alice); !errors.Is(err, ErrInvalidUpstream) {
		t.Fatalf("empty upstream: %v", err)
	}
	for _, ch := range []ChannelID{"a", "b", "c"} {
		if err := m.Bind(ModelBinding{Channel: ch, Upstream: "u-" + string(ch)}, alice); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Bind(ModelBinding{Channel: "b", Upstream: "u-b"}, alice); !errors.Is(err, ErrDuplicateBinding) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, bad := range [][]ChannelID{{"a", "b"}, {"a", "a", "b"}, {"a", "b", "z"}} {
		if err := m.Reorder(bad); !errors.Is(err, ErrBadOrder) {
			t.Fatalf("Reorder(%v) = %v", bad, err)
		}
	}
	if err := m.Reorder([]ChannelID{"c", "a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Unbind("a"); err != nil {
		t.Fatal(err)
	}
	if err := m.Unbind("a"); !errors.Is(err, ErrBindingNotFound) {
		t.Fatalf("unbind twice: %v", err)
	}
	got := []ChannelID{}
	for _, b := range m.Bindings() {
		got = append(got, b.Channel)
	}
	if !slices.Equal(got, []ChannelID{"c", "b"}) {
		t.Fatalf("bindings = %v", got)
	}
	if n := len(m.Events()); n != 6 {
		t.Fatalf("events = %d, want 6", n)
	}
}

// The description is display text the old catalog carried; any string,
// "" included, is kept and survives a snapshot.
func TestCatalogDescription(t *testing.T) {
	m, err := NewCatalogModel("m", alice, "n", thinkingCaps)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"Advanced reasoning model", ""} {
		m.SetDescription(d)
		if got := RestoreCatalogModel(m.Snapshot()).Description(); got != d {
			t.Fatalf("description %q after restore, want %q", got, d)
		}
	}
}

// How many images one request may carry: none to a model that takes no
// image, the cap a model declares, none to a model that only makes images
// and declares no cap, and no cap of the model's own otherwise, a chat
// model whose image capabilities describe its outputs included.
func TestInputImageLimit(t *testing.T) {
	in := func(m ...Modality) Modalities { return Modalities{In: m, Out: []Modality{ModalityImage}} }
	for _, c := range []struct {
		name string
		caps Capabilities
		want int
	}{
		{"text input only", Capabilities{Modalities: in(ModalityText), Image: &ImageCapabilities{MaxInputImages: 3}}, 0},
		{"declared cap", Capabilities{Modalities: in(ModalityText, ModalityImage), Image: &ImageCapabilities{MaxInputImages: 3}}, 3},
		{"image-only model declaring none", Capabilities{Modalities: in(ModalityText, ModalityImage), Image: &ImageCapabilities{MaxN: 1}}, 0},
		{"undeclared input takes images", Capabilities{Modalities: Modalities{Out: []Modality{ModalityImage}}, Image: &ImageCapabilities{}}, 0},
		{"chat model with image output", Capabilities{Modalities: Modalities{In: []Modality{ModalityText, ModalityImage},
			Out: []Modality{ModalityText, ModalityImage}}, Image: &ImageCapabilities{MaxN: 1}}, UnlimitedImages},
		{"vision chat model", Capabilities{Modalities: Modalities{In: []Modality{ModalityText, ModalityImage}}}, UnlimitedImages},
		{"image-only model without image capabilities", Capabilities{Modalities: in(ModalityText, ModalityImage)}, UnlimitedImages},
	} {
		if got := c.caps.InputImageLimit(); got != c.want {
			t.Errorf("%s: InputImageLimit = %d, want %d", c.name, got, c.want)
		}
	}
}
