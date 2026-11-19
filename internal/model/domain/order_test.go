package domain

import (
	"errors"
	"slices"
	"testing"
)

func refs(bs []ModelBinding) []BindingRef {
	out := []BindingRef{}
	for _, b := range bs {
		out = append(out, b.Ref())
	}
	return out
}

func boundModel(t *testing.T, bs ...BindingRef) *CatalogModel {
	t.Helper()
	m, err := NewCatalogModel("m", alice, "n", thinkingCaps)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bs {
		if err := m.Bind(ModelBinding{Channel: b.Channel, Upstream: b.Upstream}, alice); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// Model row 64: one channel serves the model under two upstream ids; both
// bindings are kept and removing one keeps the other.
func TestTwoUpstreamsOfOneChannel(t *testing.T) {
	a, b := BindingRef{"p", "api-a"}, BindingRef{"p", "api-b"}
	m := boundModel(t, a, b)
	if got := refs(m.Bindings()); !slices.Equal(got, []BindingRef{a, b}) {
		t.Fatalf("bindings = %v", got)
	}
	if err := m.UnbindUpstream(a); err != nil {
		t.Fatal(err)
	}
	if got := refs(m.Bindings()); !slices.Equal(got, []BindingRef{b}) {
		t.Fatalf("after unbind A = %v", got)
	}
	if err := m.UnbindUpstream(a); !errors.Is(err, ErrBindingNotFound) {
		t.Fatalf("unbind A twice: %v", err)
	}
}

// Model row 72 and old resolve_usecase.go: without an enabled priority the
// global channel order decides, unplaced channels last, ties by binding
// index; with it the listed bindings go first and the rest follow.
func TestTryOrder(t *testing.T) {
	p1, p2 := BindingRef{"p", "api-1"}, BindingRef{"p", "api-2"}
	q, r := BindingRef{"q", "api-q"}, BindingRef{"r", "api-r"}
	cases := []struct {
		name  string
		order []ChannelID
		prio  Priority
		want  []BindingRef
	}{
		{"binding index", nil, Priority{}, []BindingRef{p1, p2, q, r}},
		{"global order", []ChannelID{"r", "q"}, Priority{}, []BindingRef{r, q, p1, p2}},
		{"override off", nil, Priority{Order: []BindingRef{p2}}, []BindingRef{p1, p2, q, r}},
		{"override puts second binding first", nil, Priority{Enabled: true, Order: []BindingRef{p2}},
			[]BindingRef{p2, p1, q, r}},
		{"override then global", []ChannelID{"r", "p", "q"},
			Priority{Enabled: true, Order: []BindingRef{q, {"gone", "x"}}}, []BindingRef{q, r, p1, p2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := boundModel(t, p1, p2, q, r)
			m.SetPriority(c.prio)
			if got := refs(m.TryOrder(c.order)); !slices.Equal(got, c.want) {
				t.Fatalf("TryOrder = %v, want %v", got, c.want)
			}
		})
	}
}

// Model row 69: the context window may be cleared with 0 and never be
// negative.
func TestContextWindow(t *testing.T) {
	m := boundModel(t)
	for _, c := range []struct {
		n    int
		err  error
		want int
	}{{4096, nil, 4096}, {0, nil, 0}, {-1, ErrInvalidWindow, 0}} {
		if err := m.SetContextWindow(c.n); !errors.Is(err, c.err) || m.ContextWindow() != c.want {
			t.Fatalf("SetContextWindow(%d) = %v, window %d", c.n, err, m.ContextWindow())
		}
	}
}

// Old capability.go SupportsModality: undeclared input accepts image,
// declared input is authoritative.
func TestAccepts(t *testing.T) {
	undeclared := thinkingCaps.clone()
	undeclared.Modalities.In = nil
	if _, err := NewCatalogModel("m", alice, "n", undeclared); err != nil {
		t.Fatalf("undeclared input refused: %v", err)
	}
	textOnly := thinkingCaps.clone()
	textOnly.Modalities.In = []Modality{ModalityText}
	for _, c := range []struct {
		caps Capabilities
		want bool
	}{{undeclared, true}, {textOnly, false}, {thinkingCaps, true}} {
		if got := c.caps.Accepts(ModalityImage); got != c.want {
			t.Fatalf("Accepts(image) of %v = %v", c.caps.Modalities.In, got)
		}
	}
}

func TestCheckPermutation(t *testing.T) {
	want := []string{"a", "b", "c"}
	for _, c := range []struct {
		got []string
		ok  bool
	}{{[]string{"c", "a", "b"}, true}, {[]string{"a", "b"}, false}, {[]string{"a", "b", "c", "d"}, false},
		{[]string{"a", "a", "b"}, false}, {[]string{"a", "b", "z"}, false}} {
		if CheckPermutation(want, c.got) != c.ok {
			t.Fatalf("CheckPermutation(%v) != %v", c.got, c.ok)
		}
	}
}
