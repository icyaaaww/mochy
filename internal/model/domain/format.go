package domain

import (
	"fmt"
	"slices"
)

// Format is the closed set of wire formats a channel names. openai,
// deepseek, ollama and newapi all speak Chat Completions.
type Format string

const (
	FormatOpenAI    Format = "openai"
	FormatDeepSeek  Format = "deepseek"
	FormatAnthropic Format = "anthropic"
	FormatGoogle    Format = "google"
	FormatOllama    Format = "ollama"
)

// FormatNewAPI is a New API gateway; it speaks Chat Completions.
const FormatNewAPI Format = "newapi"

// FormatOpenRouter is OpenRouter's Chat Completions dialect.
const FormatOpenRouter Format = "openrouter"

// FormatOpenAIResponses is a format a channel may store and list but not
// call through: the pinned eino-ext openai client has no Responses API.
const FormatOpenAIResponses Format = "openairesponses"

// formatOpenAIResponses is known and refused: there is no eino-ext client.
const formatOpenAIResponses = string(FormatOpenAIResponses)

// storable is every format a channel may list, in a fixed order that
// FormatSet bits follow.
var storable = []Format{FormatOpenAI, FormatOpenAIResponses, FormatAnthropic, FormatGoogle,
	FormatOllama, FormatNewAPI, FormatOpenRouter, FormatDeepSeek}

// SupportedFormats is the request-format list the old GET
// /v1/request-formats answered, in its order.
func SupportedFormats() []Format {
	return []Format{FormatOpenAI, FormatOpenAIResponses, FormatAnthropic, FormatGoogle,
		FormatOllama, FormatNewAPI, FormatOpenRouter}
}

// ParseStoredFormat reads a format a channel may list, servable or not.
func ParseStoredFormat(s string) (Format, error) {
	f := Format(s)
	if slices.Contains(storable, f) {
		return f, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidFormat, s)
}

// Servable reports whether calls can go through f.
func Servable(f Format) bool {
	_, ok := traits[f]
	return ok
}

// Searchable reports whether f has a built-in web search.
func Searchable(f Format) bool { return traits[f].Search }

// FormatSet is a subset of the storable formats; the zero set means all of
// a channel's formats.
type FormatSet uint16

// NewFormatSet builds a set of storable formats.
func NewFormatSet(fs []Format) (FormatSet, error) {
	var s FormatSet
	for _, f := range fs {
		if _, err := ParseStoredFormat(string(f)); err != nil {
			return 0, err
		}
		s |= 1 << slices.Index(storable, f)
	}
	return s, nil
}

func (s FormatSet) Has(f Format) bool {
	i := slices.Index(storable, f)
	return i >= 0 && s&(1<<i) != 0
}

// Formats lists the set in storable order.
func (s FormatSet) Formats() []Format {
	var out []Format
	for _, f := range storable {
		if s.Has(f) {
			out = append(out, f)
		}
	}
	return out
}

// SubsetOf reports whether every format in s is listed in channel; the zero
// set (all of the channel's formats) is always a subset.
func (s FormatSet) SubsetOf(channel []Format) bool {
	if s == 0 {
		return true
	}
	allowed, err := NewFormatSet(channel)
	return err == nil && s&^allowed == 0
}

// FormatTraits are what a format can carry beyond the common message shape.
type FormatTraits struct {
	// ImageURL: the upstream fetches image URLs itself.
	ImageURL bool
	// Chat: the format speaks Chat Completions.
	Chat bool
	// Search: one request can ask the provider to search the web with its
	// own search tool and report the results in structured form. Chat
	// Completions has none; OpenAI's latest models search only through
	// the Responses API, which is not callable.
	Search bool
}

var traits = map[Format]FormatTraits{
	FormatOpenAI:    {ImageURL: true, Chat: true},
	FormatDeepSeek:  {ImageURL: false, Chat: true},
	FormatAnthropic: {ImageURL: true, Search: true},
	FormatGoogle:    {ImageURL: false, Search: true},
	FormatOllama:    {ImageURL: false, Chat: true},
	FormatNewAPI:    {ImageURL: true, Chat: true},
	// OpenRouter fetches image URLs for the models it routes, as OpenAI does.
	FormatOpenRouter: {ImageURL: true, Search: true},
}

// ParseFormat reads a Format name.
func ParseFormat(s string) (Format, error) {
	f := Format(s)
	if _, ok := traits[f]; ok {
		return f, nil
	}
	if s == formatOpenAIResponses {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedFormat, s)
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidFormat, s)
}

// effectiveFormat is the format a binding calls through: the first format
// in the binding's subset (or in all channel formats when the subset shares
// none with the channel) that accept admits.
func effectiveFormat(channel []Format, subset FormatSet, accept func(Format) bool) (Format, bool) {
	pick := channel
	if subset != 0 {
		var in []Format
		for _, f := range channel {
			if subset.Has(f) {
				in = append(in, f)
			}
		}
		if len(in) > 0 {
			pick = in
		}
	}
	for _, f := range pick {
		if accept(f) {
			return f, true
		}
	}
	return "", false
}

// TraitsOf returns the traits of a valid format.
func TraitsOf(f Format) FormatTraits { return traits[f] }

// InlineImage reports whether images must be sent as inline data: unless
// the public URL is reachable and the format takes image URLs.
func InlineImage(publicURL, formatImageURL bool) bool { return !publicURL || !formatImageURL }
