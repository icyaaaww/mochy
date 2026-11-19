package tool_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/inbox/domain"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// FuzzIntentArgs: whatever arguments the model writes for AskUserQuestion,
// the call either fails with ErrInvalidPrompts, whose text for the model is
// one {"error": ...} object and the same every time, or it encodes an
// intent that holds the tool's bounds: 1-4 questions with unique texts, each
// with 2-4 options with unique labels, every text non-blank and within its
// rune limit. The same arguments encode to the same Deferred.
func FuzzIntentArgs(f *testing.F) {
	f.Add(validArgs)
	f.Add(`{"questions":[]}`)
	f.Add(`{"questions":null}`)
	f.Add(`null`)
	f.Add(`[]`)
	f.Add(`{`)
	f.Add(`{"questions":[{"question":"q","options":[{"label":"a"},{"label":"b"}]},{"question":"q","options":[{"label":"a"},{"label":"b"}]}]}`)
	f.Add(`{"questions":[{"question":" ","options":[{"label":"a"},{"label":"b"}]}]}`)
	f.Add(`{"questions":[{"question":"q","options":[{"label":"a"},{"label":" a "}]}]}`)
	f.Add(`{"questions":[{"question":"q","options":[{"label":"a"},{"label":"` + "\u200b" + `"}]}]}`)
	f.Add(`{"questions":[{"question":"q","header":"` + strings.Repeat("h", domain.HeaderLimit+1) + `","options":[{"label":"a"},{"label":"b"}]}]}`)
	f.Add(`{"questions":[{"question":"` + strings.Repeat("字", domain.QuestionLimit) + `","options":[{"label":"a"},{"label":"b"}]}]}`)
	f.Add(`{"questions":[{"question":"` + strings.Repeat("字", domain.QuestionLimit+1) + `","options":[{"label":"a"},{"label":"b"}]}]}`)
	f.Add(`{"questions":[{"question":"q","options":[{"label":"a","preview":"` + strings.Repeat("p", domain.PreviewLimit+1) + `"},{"label":"b"}]}]}`)
	f.Fuzz(func(t *testing.T, args string) {
		sc := scope()
		d, err := inboxtool.AskUser{}.Intent(context.Background(), sc, args)
		if err != nil {
			if !errors.Is(err, domain.ErrInvalidPrompts) {
				t.Fatalf("refused with %v, want ErrInvalidPrompts", err)
			}
			text := toolrt.ErrorText(err)
			var envelope map[string]string
			if json.Unmarshal([]byte(text), &envelope) != nil || len(envelope) != 1 || envelope["error"] == "" {
				t.Fatalf("the model reads %q, want one {\"error\": ...} object", text)
			}
			_, again := inboxtool.AskUser{}.Intent(context.Background(), sc, args)
			if toolrt.ErrorText(again) != text {
				t.Fatalf("the same arguments read %q, then %q", text, toolrt.ErrorText(again))
			}
			return
		}
		if d.Kind != tool.DeferQuestion || d.Exec != sc.Exec || d.Pos != sc.Pos {
			t.Fatalf("Deferred %+v does not name the call", d)
		}
		var in domain.AskIntent
		if err := json.Unmarshal(d.Intent, &in); err != nil {
			t.Fatalf("intent does not decode: %v", err)
		}
		checkPrompts(t, in.Prompts)
		again, err := inboxtool.AskUser{}.Intent(context.Background(), sc, args)
		if err != nil || !reflect.DeepEqual(d, again) {
			t.Fatalf("the same arguments gave %+v, then %+v, %v", d, again, err)
		}
	})
}

func checkPrompts(t *testing.T, ps []domain.Prompt) {
	t.Helper()
	if len(ps) < 1 || len(ps) > 4 {
		t.Fatalf("%d questions accepted, want 1-4", len(ps))
	}
	texts := map[string]bool{}
	within := func(what, s string, limit int) {
		t.Helper()
		if utf8.RuneCountInString(s) > limit {
			t.Fatalf("%s is %d characters, the limit is %d", what, utf8.RuneCountInString(s), limit)
		}
	}
	for _, p := range ps {
		text := strings.TrimSpace(p.Text)
		if text == "" || texts[text] {
			t.Fatalf("question text %q is blank or repeated", p.Text)
		}
		texts[text] = true
		within("question", p.Text, domain.QuestionLimit)
		within("header", p.Header, domain.HeaderLimit)
		if len(p.Options) < 2 || len(p.Options) > 4 {
			t.Fatalf("%d options accepted, want 2-4", len(p.Options))
		}
		labels := map[string]bool{}
		for _, o := range p.Options {
			label := strings.TrimSpace(o.Label)
			if label == "" || labels[label] {
				t.Fatalf("option label %q is blank or repeated", o.Label)
			}
			labels[label] = true
			within("label", o.Label, domain.LabelLimit)
			within("description", o.Description, domain.DescriptionLimit)
			within("preview", o.Preview, domain.PreviewLimit)
		}
	}
}
