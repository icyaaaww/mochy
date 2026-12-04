package domain

import (
	"fmt"
	"math"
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
	Modalities    Modalities
	Thinking      ThinkingSupport
	Limits        Limits
	SupportsTools *bool
	Image         *ImageCapabilities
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
	if !c.OutputsText() && (len(t.Levels) > 0 || t.Default != "") {
		return fmt.Errorf("%w: pure image model cannot declare thinking levels", ErrInvalidCapabilities)
	}
	if t.FollowsFamily() {
		if t.Default != "" {
			return fmt.Errorf("%w: a family ladder takes no default", ErrInvalidCapabilities)
		}
	} else if err := CheckLadder(t.Levels); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCapabilities, err)
	} else if t.Default != "" && !slices.Contains(t.Levels, t.Default) {
		return fmt.Errorf("%w: thinking levels must include the default", ErrInvalidCapabilities)
	}
	if c.Image != nil {
		if !c.OutputsImage() {
			return fmt.Errorf("%w: image capabilities require image output modality", ErrInvalidCapabilities)
		}
		if err := c.Image.validate(); err != nil {
			return err
		}
	}
	if c.Limits.ContextWindow < 0 || c.Limits.MaxOutput < 0 {
		return fmt.Errorf("%w: limits", ErrInvalidCapabilities)
	}
	if c.Limits.ContextWindow > 0 && c.Limits.MaxOutput > c.Limits.ContextWindow {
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

// AcceptsImage reports whether the model accepts image inputs.
func (c Capabilities) AcceptsImage() bool { return c.Accepts(ModalityImage) }

// UnlimitedImages is the InputImageLimit of a model that sets no cap of
// its own.
const UnlimitedImages = math.MaxInt

// InputImageLimit is how many images one request to the model may carry:
// none when it takes no image input; the cap its image capabilities
// declare; none when it only makes images and declares no cap, since its
// image requests then take a prompt alone; else UnlimitedImages.
func (c Capabilities) InputImageLimit() int {
	switch {
	case !c.AcceptsImage():
		return 0
	case c.Image != nil && c.Image.MaxInputImages > 0:
		return c.Image.MaxInputImages
	case c.Image != nil && c.IsPureImage():
		return 0
	}
	return UnlimitedImages
}

// Outputs reports whether the model can produce modality m. Empty Out defaults
// to [ModalityText] for backward compatibility with existing catalog rows.
func (c Capabilities) Outputs(m Modality) bool {
	if len(c.Modalities.Out) == 0 {
		return m == ModalityText
	}
	return slices.Contains(c.Modalities.Out, m)
}

// OutputsText reports whether the model produces text output.
func (c Capabilities) OutputsText() bool { return c.Outputs(ModalityText) }

// OutputsImage reports whether the model produces image output.
func (c Capabilities) OutputsImage() bool { return c.Outputs(ModalityImage) }

// IsPureImage reports whether the model produces images only (no text output).
func (c Capabilities) IsPureImage() bool { return !c.OutputsText() && c.OutputsImage() }

// ToolsSupported reports whether the model supports Agent tool calling.
// Explicit SupportsTools overrides the default (OutputsText()).
func (c Capabilities) ToolsSupported() bool {
	if c.SupportsTools != nil {
		return *c.SupportsTools
	}
	return c.OutputsText()
}

func (c Capabilities) clone() Capabilities {
	c.Modalities.In = slices.Clone(c.Modalities.In)
	c.Modalities.Out = slices.Clone(c.Modalities.Out)
	c.Thinking.Levels = slices.Clone(c.Thinking.Levels)
	if len(c.Thinking.Levels) == 0 {
		c.Thinking.Levels = nil
	}
	if c.SupportsTools != nil {
		v := *c.SupportsTools
		c.SupportsTools = &v
	}
	c.Image = c.Image.Clone()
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
