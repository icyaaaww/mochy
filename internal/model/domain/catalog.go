package domain

import (
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
)

// ModelBinding says a channel serves a catalog model under the upstream
// model name Upstream, through Formats of the channel's formats (zero: all).
type ModelBinding struct {
	Channel  ChannelID
	Upstream string
	Formats  FormatSet
}

type Modality string

const (
	ModalityText  Modality = "text"
	ModalityImage Modality = "image"
	ModalityFile  Modality = "file"
)

type Modalities struct{ In, Out []Modality }

// ThinkingSupport is a catalog model's thinking ladder, least first. Nil
// Levels follows the family of the model's client key (main #151 null):
// the ladder is the family's as the table is now, read at route time, and
// a model of no family has none. Levels set are the user's ladder (see
// CheckLadder). Default "" sends no thinking setting for an unset level,
// so the model thinks as its vendor's default does; a declared default
// must be on the ladder.
type ThinkingSupport struct {
	Levels  []kernel.ThinkingLevel
	Default kernel.ThinkingLevel
}

// FollowsFamily reports whether the ladder is the family's, not the user's.
func (t ThinkingSupport) FollowsFamily() bool { return len(t.Levels) == 0 }

type Limits struct{ ContextWindow, MaxOutput int }

// Capabilities are what a catalog model can do.
type Capabilities struct {
	Modalities Modalities
	Thinking   ThinkingSupport
	Limits     Limits
}

func (c Capabilities) validate() error {
	for _, set := range [][]Modality{c.Modalities.In, c.Modalities.Out} {
		for _, m := range set {
			if m != ModalityText && m != ModalityImage && m != ModalityFile {
				return fmt.Errorf("%w: modality %q", ErrInvalidCapabilities, m)
			}
		}
	}
	if len(c.Modalities.In) > 0 && !slices.Contains(c.Modalities.In, ModalityText) {
		return fmt.Errorf("%w: input must include text", ErrInvalidCapabilities)
	}
	t := c.Thinking
	if t.FollowsFamily() {
		if t.Default != "" {
			return fmt.Errorf("%w: a family ladder takes no default", ErrInvalidCapabilities)
		}
	} else if err := CheckLadder(t.Levels); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCapabilities, err)
	} else if t.Default != "" && !slices.Contains(t.Levels, t.Default) {
		return fmt.Errorf("%w: thinking levels must include the default", ErrInvalidCapabilities)
	}
	if c.Limits.ContextWindow <= 0 || c.Limits.MaxOutput <= 0 || c.Limits.MaxOutput > c.Limits.ContextWindow {
		return fmt.Errorf("%w: limits", ErrInvalidCapabilities)
	}
	return nil
}

// Accepts reports whether the model takes input of modality m. A model
// with no declared input modalities accepts every modality, as the old
// capability registry did for an unknown model; declared ones are
// authoritative.
func (c Capabilities) Accepts(m Modality) bool {
	return len(c.Modalities.In) == 0 || slices.Contains(c.Modalities.In, m)
}

func (c Capabilities) clone() Capabilities {
	c.Modalities.In = slices.Clone(c.Modalities.In)
	c.Modalities.Out = slices.Clone(c.Modalities.Out)
	c.Thinking.Levels = slices.Clone(c.Thinking.Levels)
	if len(c.Thinking.Levels) == 0 {
		c.Thinking.Levels = nil
	}
	return c
}

// ResolveThinking keeps auto for the protocol to encode. Unset uses the
// default; a level on the ladder is itself, another the nearest one there.
// A word with nothing near sends nothing, so an agent saved with another
// ladder's word still runs.
func ResolveThinking(want kernel.ThinkingLevel, t ThinkingSupport) kernel.ThinkingLevel {
	if want == kernel.ThinkingAuto {
		return want
	}
	if want == "" {
		return t.Default
	}
	return Nearest(want, t.Levels)
}

// CanBind reports whether a model of scope m may bind a channel of scope c.
func CanBind(m, c Scope) bool { return m == c }
