package tool_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

const validArgs = `{"questions":[{"question":"Which database?","header":"DB","multiSelect":false,` +
	`"options":[{"label":"pg","description":"Postgres","preview":"CREATE TABLE"},{"label":"sqlite","description":"file"}]}]}`

func scope() toolrt.Scope {
	return toolrt.Scope{Owner: "o1", Run: "r1", Branch: "b1", Exec: "x1", Pos: tool.Pos{Round: 3, Index: 1}}
}

func TestShape(t *testing.T) {
	var at inboxtool.AskUser
	info, err := at.Info(context.Background())
	if err != nil || info.Name != "AskUserQuestion" || info.ParamsOneOf == nil {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	for _, want := range []string{`Users will always be able to select "Other"`, "away for 30s before starting to answer (or 30m after starting)"} {
		if !strings.Contains(info.Desc, want) {
			t.Errorf("description lacks %q", want)
		}
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(js)
	for _, field := range []string{`"question"`, `"multiSelect"`, `"preview"`, `"header"`} {
		if !strings.Contains(string(b), field) {
			t.Errorf("schema lacks %s: %s", field, b)
		}
	}
	qs := js.Properties.Value("questions")
	opts := qs.Items.Properties.Value("options")
	for _, c := range []struct {
		name     string
		min, max *uint64
		wantMin  uint64
	}{{"questions", qs.MinItems, qs.MaxItems, 1}, {"options", opts.MinItems, opts.MaxItems, 2}} {
		if c.min == nil || *c.min != c.wantMin || c.max == nil || *c.max != 4 {
			t.Errorf("%s: minItems %v, maxItems %v; want %d and 4", c.name, c.min, c.max, c.wantMin)
		}
	}
	long, _ := inboxtool.AskUser{Policy: domain.AwayPolicy{AwayTimeout: 2 * time.Minute, EngagedTimeout: 15 * time.Minute}}.Info(context.Background())
	if !strings.Contains(long.Desc, "away for 2m before") || !strings.Contains(long.Desc, "(or 15m after") {
		t.Errorf("configured away timeouts not in the description: %s", long.Desc)
	}
	tr := at.Traits()
	if tr.Idempotent != tool.Yes || tr.Yieldable != tool.No || tr.Defers != tool.DeferQuestion || tr.Group == "" {
		t.Fatalf("Traits = %+v", tr)
	}
	if _, err := at.InvokableRun(context.Background(), validArgs); !errors.Is(err, inboxtool.ErrIntentOnly) {
		t.Fatalf("InvokableRun err = %v, want ErrIntentOnly", err)
	}
}

// Intent only encodes: the Deferred names the scope's exec and position,
// and the same call gives the same Deferred.
func TestIntent(t *testing.T) {
	ctx := context.Background()
	d, err := inboxtool.AskUser{}.Intent(ctx, scope(), validArgs)
	if err != nil {
		t.Fatalf("Intent: %v", err)
	}
	if d.Kind != tool.DeferQuestion || d.Exec != "x1" || d.Pos != scope().Pos || len(d.Intent) == 0 {
		t.Fatalf("Deferred = %+v", d)
	}
	again, _ := inboxtool.AskUser{}.Intent(ctx, scope(), validArgs)
	if !reflect.DeepEqual(d, again) {
		t.Fatalf("repeated Intent gave %+v, then %+v", d, again)
	}
	for _, c := range []struct {
		name, args string
	}{
		{"not json", `{`},
		{"no questions", `{"questions":[]}`},
		{"one option", `{"questions":[{"question":"q","options":[{"label":"a"}]}]}`},
		{"repeated label", `{"questions":[{"question":"q","options":[{"label":"a"},{"label":"a"}]}]}`},
		{"no text", `{"questions":[{"options":[{"label":"a"},{"label":"b"}]}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := inboxtool.AskUser{}.Intent(ctx, scope(), c.args)
			if !errors.Is(err, domain.ErrInvalidPrompts) {
				t.Fatalf("err = %v, want ErrInvalidPrompts", err)
			}
		})
	}
}

// A count outside the schema's limits is the error result the old tool
// gave: the validation text alone in the error envelope.
func TestIntentCountErrorText(t *testing.T) {
	q := func(n int) string {
		opts := make([]string, n)
		for i := range opts {
			opts[i] = fmt.Sprintf(`{"label":"o%d","description":"d"}`, i)
		}
		return `{"question":"Q?","header":"H","multiSelect":false,"options":[` + strings.Join(opts, ",") + `]}`
	}
	for _, c := range []struct{ name, args, want string }{
		{"no questions", `{"questions":[]}`, `{"error":"questions must contain 1-4 items, got 0"}`},
		{"five questions", `{"questions":[` + strings.Join([]string{
			strings.Replace(q(2), "Q?", "Q1?", 1), strings.Replace(q(2), "Q?", "Q2?", 1), strings.Replace(q(2), "Q?", "Q3?", 1),
			strings.Replace(q(2), "Q?", "Q4?", 1), strings.Replace(q(2), "Q?", "Q5?", 1)}, ",") + `]}`,
			`{"error":"questions must contain 1-4 items, got 5"}`},
		{"one option", `{"questions":[` + q(1) + `]}`, `{"error":"questions[0].options must contain 2-4 items, got 1"}`},
		{"five options", `{"questions":[` + q(5) + `]}`, `{"error":"questions[0].options must contain 2-4 items, got 5"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := inboxtool.AskUser{}.Intent(context.Background(), scope(), c.args)
			if !errors.Is(err, domain.ErrInvalidPrompts) {
				t.Fatalf("err = %v, want ErrInvalidPrompts", err)
			}
			if got := toolrt.ErrorText(err); got != c.want {
				t.Fatalf("model reads %s, want %s", got, c.want)
			}
		})
	}
	for _, n := range []int{2, 4} {
		if _, err := (inboxtool.AskUser{}).Intent(context.Background(), scope(), `{"questions":[`+q(n)+`]}`); err != nil {
			t.Errorf("%d options: %v", n, err)
		}
	}
}

// Port of TestValidateAskUserInput row 16 andTestAskUserTool_Run's
// over-limit case: 500 runes pass; 501 is an error the model reads and
// fixes, and no Deferred is made, so nothing parks.
func TestIntentRuneLimit(t *testing.T) {
	args := func(n int) string {
		return `{"questions":[{"question":"` + strings.Repeat("问", n) + `","header":"H","multiSelect":false,` +
			`"options":[{"label":"a","description":"x"},{"label":"b","description":"y"}]}]}`
	}
	if _, err := (inboxtool.AskUser{}).Intent(context.Background(), scope(), args(500)); err != nil {
		t.Fatalf("500 runes: %v", err)
	}
	d, err := inboxtool.AskUser{}.Intent(context.Background(), scope(), args(501))
	if err == nil || !strings.Contains(err.Error(), "questions[0].question is 501 characters, the limit is 500: shorten it") {
		t.Fatalf("501 runes: %v", err)
	}
	if d.Kind != "" {
		t.Fatalf("an over-limit call made a Deferred: %+v", d)
	}
}

func TestApprovalDeferred(t *testing.T) {
	d, err := inboxtool.ApprovalDeferred("x1", scope().Pos, "m1")
	if err != nil || d.Kind != tool.DeferQuestion || d.Exec != "x1" {
		t.Fatalf("ApprovalDeferred = %+v, %v", d, err)
	}
	if _, err := inboxtool.ApprovalDeferred("x1", scope().Pos, ""); !errors.Is(err, domain.ErrInvalidSubject) {
		t.Fatalf("empty machine err = %v, want ErrInvalidSubject", err)
	}
}

var t0 = time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
