package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzAnswerOf: any JSON a client sends as an answer, applied to a two-
// prompt question (one single-select, one multi-select), is either refused
// with ErrInvalidAnswer, which leaves the question as it was, or becomes an
// outcome that is a valid conclusion of that question: one selection per
// prompt, every label one of the prompt's own and chosen once, at least one
// choice and exactly one for a single-select, free text trimmed and within
// its limit. Answering with that outcome's own answer changes nothing.
func FuzzAnswerOf(f *testing.F) {
	for _, s := range []string{
		`{"selections":[{"labels":["a"]},{"labels":["x","y"]}]}`,
		`{"selections":[{"other":"  free \n"},{"labels":["z"],"other":"w"}]}`,
		`{"selections":[{"labels":["a","a"]},{"labels":["x"]}]}`,
		`{"selections":[{"labels":["a"]}]}`,
		`{"selections":[{"labels":["a"]},{"labels":["x"]},{"labels":["x"]}]}`,
		`{"selections":[{"other":"   "},{"labels":["x"]}]}`,
		`{"selections":[{},{"labels":["x"]}]}`,
		`{"selections":[{"labels":["a"]},{}]}`,
		`{"selections":[{"labels":["a"]},{"other":" \t "}]}`,
		`{"selections":[{"labels":["nope"]},{"labels":["x"]}]}`,
		`{"verdict":{"approve":true,"scope":"once"}}`,
		`{"selections":[{"labels":["a"]},{"labels":["x"]}],"verdict":{"approve":false}}`,
		`{"selections":null}`, `{}`, `null`, `[]`,
	} {
		f.Add([]byte(s))
	}
	f.Add([]byte(`{"selections":[{"other":"` + strings.Repeat("字", OtherLimit) + `"},{"labels":["x"]}]}`))
	f.Add([]byte(`{"selections":[{"other":"` + strings.Repeat("字", OtherLimit+1) + `"},{"labels":["x"]}]}`))
	q := askQ(f, "r1", "c1", func(*AskSpec) {})
	f.Fuzz(func(t *testing.T, data []byte) {
		var a Answer
		if json.Unmarshal(data, &a) != nil {
			return
		}
		o, err := AnswerOf(q, a)
		if err != nil {
			if !errors.Is(err, ErrInvalidAnswer) {
				t.Fatalf("refused with %v, want ErrInvalidAnswer", err)
			}
			return
		}
		if err := ValidOutcome(q, o); err != nil {
			t.Fatalf("AnswerOf gave an outcome that does not conclude the question: %v", err)
		}
		if o.Kind != OutcomeAnswered || o.Answer == nil || len(o.Answer.Selections) != len(prompts()) || o.Answer.Verdict != nil {
			t.Fatalf("outcome %+v: want an answer with one selection per prompt and no verdict", o)
		}
		for i, s := range o.Answer.Selections {
			p := prompts()[i]
			choices := len(s.Labels)
			if s.Other != "" {
				choices++
			}
			if choices == 0 || !p.MultiSelect && choices != 1 {
				t.Fatalf("prompt %d: %d choices in %+v", i, choices, s)
			}
			if s.Other != strings.TrimSpace(s.Other) || utf8.RuneCountInString(s.Other) > OtherLimit {
				t.Fatalf("prompt %d: free text %q not trimmed or past its limit", i, s.Other)
			}
			for j, l := range s.Labels {
				if !slices.ContainsFunc(p.Options, func(o Option) bool { return o.Label == l }) || slices.Contains(s.Labels[:j], l) {
					t.Fatalf("prompt %d: label %q unknown or repeated", i, l)
				}
			}
		}
		again, err := AnswerOf(q, *o.Answer)
		if err != nil || !again.Answer.Equal(*o.Answer) {
			t.Fatalf("answering with the answer again: %+v, %v; want the same", again, err)
		}
	})
}
