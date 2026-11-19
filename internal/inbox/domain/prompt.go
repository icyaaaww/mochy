package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

type QuestionKind string

const (
	KindQuestion QuestionKind = "question"
	KindApproval QuestionKind = "approval"
)

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

// Prompt is one question. A question always offers the free-text "Other"
// choice besides its options.
type Prompt struct {
	Header      string   `json:"header,omitempty"`
	Text        string   `json:"text"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

// Rune limits of a question's text; OtherLimit is the answer's free text.
const (
	QuestionLimit    = 500
	HeaderLimit      = 24
	LabelLimit       = 60
	DescriptionLimit = 300
	PreviewLimit     = 8000
	OtherLimit       = 2000
)

type SubjectKind string

const MountMachine SubjectKind = "mount_machine"

type Scope string

const (
	ScopeOnce    Scope = "once"
	ScopeSession Scope = "session"
)

// ApprovalSubject is what an approval asks about. Scope is the requested
// scope and may be empty; Label is how the user knows Target, read from its
// stored row, and may be empty.
type ApprovalSubject struct {
	Kind   SubjectKind `json:"kind"`
	Target string      `json:"target"`
	Scope  Scope       `json:"scope,omitempty"`
	Label  string      `json:"label,omitempty"`
}

func validScope(s Scope) bool { return s == ScopeOnce || s == ScopeSession }

// promptError is a question the model asked wrongly. Its text is the old
// tool's, the call's whole error result, which the model reads and fixes;
// it is ErrInvalidPrompts.
type promptError struct{ msg string }

func (e *promptError) Error() string { return e.msg }

func (e *promptError) Is(target error) bool { return target == ErrInvalidPrompts }

func promptErrorf(format string, a ...any) error { return &promptError{msg: fmt.Sprintf(format, a...)} }

// validatePrompts returns the old tool's texts as prompt errors.
func validatePrompts(ps []Prompt) error {
	if n := len(ps); n < 1 || n > 4 {
		return promptErrorf("questions must contain 1-4 items, got %d", n)
	}
	seenText := map[string]bool{}
	for i, p := range ps {
		text := strings.TrimSpace(p.Text)
		if text == "" {
			return promptErrorf("questions[%d].question is empty", i)
		}
		field := fmt.Sprintf("questions[%d]", i)
		if err := checkRunes(field+".question", p.Text, QuestionLimit); err != nil {
			return err
		}
		if err := checkRunes(field+".header", p.Header, HeaderLimit); err != nil {
			return err
		}
		if seenText[text] {
			return promptErrorf("question texts must be unique: %q", text)
		}
		seenText[text] = true
		if err := validateOptions(field, p.Options); err != nil {
			return err
		}
	}
	return nil
}

func validateOptions(field string, os []Option) error {
	if n := len(os); n < 2 || n > 4 {
		return promptErrorf("%s.options must contain 2-4 items, got %d", field, n)
	}
	seen := map[string]bool{}
	for j, o := range os {
		f := fmt.Sprintf("%s.options[%d]", field, j)
		label := strings.TrimSpace(o.Label)
		if label == "" {
			return promptErrorf("%s.label is empty", f)
		}
		for _, c := range []struct {
			name, text string
			limit      int
		}{{".label", o.Label, LabelLimit}, {".description", o.Description, DescriptionLimit}, {".preview", o.Preview, PreviewLimit}} {
			if err := checkRunes(f+c.name, c.text, c.limit); err != nil {
				return err
			}
		}
		if seen[label] {
			return promptErrorf("option labels must be unique within a question: %q", label)
		}
		seen[label] = true
	}
	return nil
}

// checkRunes rejects text longer than limit characters, saying by how much
// so the model can shorten it.
func checkRunes(field, text string, limit int) error {
	if n := utf8.RuneCountInString(text); n > limit {
		return promptErrorf("%s is %d characters, the limit is %d: shorten it", field, n, limit)
	}
	return nil
}

func validateSubject(s *ApprovalSubject) error {
	switch {
	case s == nil:
		return fmt.Errorf("%w: missing", ErrInvalidSubject)
	case s.Kind != MountMachine:
		return fmt.Errorf("%w: kind %q", ErrInvalidSubject, s.Kind)
	case s.Target == "":
		return fmt.Errorf("%w: empty target", ErrInvalidSubject)
	case s.Scope != "" && !validScope(s.Scope):
		return fmt.Errorf("%w: scope %q", ErrInvalidSubject, s.Scope)
	}
	return nil
}

// Selection answers one Prompt: chosen labels, or Other free text.
type Selection struct {
	Labels []string `json:"labels,omitempty"`
	Other  string   `json:"other,omitempty"`
}

// Verdict answers an approval; Scope is the granted scope when approved.
type Verdict struct {
	Approve bool  `json:"approve"`
	Scope   Scope `json:"scope,omitempty"`
}

func Approve(s Scope) Verdict { return Verdict{Approve: true, Scope: s} }
func Deny() Verdict           { return Verdict{} }

// Answer carries one Selection per Prompt, or a Verdict for an approval.
type Answer struct {
	Selections []Selection `json:"selections,omitempty"`
	Verdict    *Verdict    `json:"verdict,omitempty"`
}

func (a Answer) Equal(b Answer) bool {
	if (a.Verdict == nil) != (b.Verdict == nil) || (a.Verdict != nil && *a.Verdict != *b.Verdict) {
		return false
	}
	return slices.EqualFunc(a.Selections, b.Selections, func(x, y Selection) bool {
		return x.Other == y.Other && slices.Equal(x.Labels, y.Labels)
	})
}
