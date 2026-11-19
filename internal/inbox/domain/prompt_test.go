package domain

import (
	"errors"
	"strings"
	"testing"
)

// Port of TestValidateAskUserInput (row 16): limits count runes, and each
// failure names the field so the model can fix it.
func TestValidatePrompts(t *testing.T) {
	q := func(text string, labels ...string) Prompt {
		p := Prompt{Text: text}
		for _, l := range labels {
			p.Options = append(p.Options, Option{Label: l})
		}
		return p
	}
	tests := []struct {
		name string
		ps   []Prompt
		want string
	}{
		{"500 runes", []Prompt{q(strings.Repeat("问", 500), "a", "b")}, ""},
		{"501 runes", []Prompt{q(strings.Repeat("问", 501), "a", "b")},
			"questions[0].question is 501 characters, the limit is 500: shorten it"},
		{"header", []Prompt{{Text: "Q?", Header: strings.Repeat("h", 25), Options: []Option{{Label: "a"}, {Label: "b"}}}},
			"questions[0].header is 25 characters, the limit is 24"},
		{"label", []Prompt{q("Q?", "a", strings.Repeat("l", 61))}, "questions[0].options[1].label is 61 characters, the limit is 60"},
		{"description", []Prompt{{Text: "Q?", Options: []Option{{Label: "a", Description: strings.Repeat("d", 301)}, {Label: "b"}}}},
			"questions[0].options[0].description is 301 characters, the limit is 300"},
		{"preview", []Prompt{{Text: "Q?", Options: []Option{{Label: "a"}, {Label: "b", Preview: strings.Repeat("p", 8001)}}}},
			"questions[0].options[1].preview is 8001 characters, the limit is 8000"},
		{"preview at limit", []Prompt{{Text: "Q?", Options: []Option{{Label: "a"}, {Label: "b", Preview: strings.Repeat("p", 8000)}}}}, ""},
		{"no questions", nil, "questions must contain 1-4 items, got 0"},
		{"five questions", []Prompt{q("1", "a", "b"), q("2", "a", "b"), q("3", "a", "b"), q("4", "a", "b"), q("5", "a", "b")},
			"got 5"},
		{"blank question", []Prompt{q(" \t", "a", "b")}, "questions[0].question is empty"},
		{"repeated question", []Prompt{q("Q?", "a", "b"), q(" Q? ", "a", "b")}, "question texts must be unique"},
		{"one option", []Prompt{q("Q?", "a")}, "questions[0].options must contain 2-4 items, got 1"},
		{"five options", []Prompt{q("Q?", "a", "b", "c", "d", "e")}, "got 5"},
		{"blank label", []Prompt{q("Q?", "a", " ")}, "questions[0].options[1].label is empty"},
		{"repeated label", []Prompt{q("Q?", "a", " a")}, "option labels must be unique within a question"},
		{"same label in two questions", []Prompt{q("Q1?", "a", "b"), q("Q2?", "a", "b")}, ""},
	}
	for _, tt := range tests {
		err := validatePrompts(tt.ps)
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (!errors.Is(err, ErrInvalidPrompts) || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
}

// Port of TestValidateAnswers (row 30): picks must be options, at least
// one pick or Other, single-select allows one, Other is trimmed and capped.
func TestValidateAnswers(t *testing.T) {
	q := askQ(t, "r1", "c1", func(*AskSpec) {})
	tests := []struct {
		name string
		a    Answer
		ok   bool
	}{
		{"one each", Answer{Selections: []Selection{sel("a"), sel("x", "z")}}, true},
		{"other alone", Answer{Selections: []Selection{{Other: "mine"}, sel("y")}}, true},
		{"other at limit", Answer{Selections: []Selection{{Other: strings.Repeat("字", 2000)}, sel("y")}}, true},
		{"other too long", Answer{Selections: []Selection{{Other: strings.Repeat("字", 2001)}, sel("y")}}, false},
		{"unknown label", Answer{Selections: []Selection{sel("c"), sel("x")}}, false},
		{"repeated label", Answer{Selections: []Selection{sel("a"), sel("x", "x")}}, false},
		{"two picks single select", Answer{Selections: []Selection{sel("a", "b"), sel("x")}}, false},
		{"pick and other single select", Answer{Selections: []Selection{{Labels: []string{"a"}, Other: "o"}, sel("x")}}, false},
		{"empty", Answer{Selections: []Selection{{}, sel("x")}}, false},
		{"blank other", Answer{Selections: []Selection{{Other: "  "}, sel("x")}}, false},
		{"too few", Answer{Selections: []Selection{sel("a")}}, false},
		{"verdict", Answer{Verdict: ptr(Deny())}, false},
	}
	for _, tt := range tests {
		_, err := AnswerOf(q, tt.a)
		if tt.ok != (err == nil) || (!tt.ok && !errors.Is(err, ErrInvalidAnswer)) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	o, err := AnswerOf(q, Answer{Selections: []Selection{{Other: "  mine \n"}, sel("y")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := o.Answer.Selections[0].Other; got != "mine" {
		t.Errorf("stored other %q, want it trimmed", got)
	}
}
