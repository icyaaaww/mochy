package migrate

import (
	"strings"
	"testing"

	"github.com/mochyai/difftest/scenario"
)

// A list whose order neither side promises is judged as a set; what the
// rows say, and the usage summary's order by total, are still judged.
func TestJudgeUnorderedLists(t *testing.T) {
	// A binding is "model" or "model:format"; ids are judged by relation, so
	// a binding that differs says so in a business field.
	providers := func(models ...string) scenario.HTTPFrame {
		var bs []any
		for _, m := range models {
			model, format, ok := strings.Cut(m, ":")
			if !ok {
				format = "anthropic"
			}
			bs = append(bs, map[string]any{"model_id": model, "supported_formats": []any{format}})
		}
		return scenario.HTTPFrame{Step: "/v1/providers u", Method: "GET", Path: "/v1/providers", Status: 200,
			Body: []any{map[string]any{"id": "chan-a", "name": "A", "bindings": bs}}}
	}
	row := func(user, model string, total, calls float64) map[string]any {
		return map[string]any{"user_id": user, "model": model, "total_tokens": total, "calls": calls}
	}
	usage := func(rows ...map[string]any) scenario.HTTPFrame {
		var rs []any
		for _, r := range rows {
			rs = append(rs, r)
		}
		return scenario.HTTPFrame{Step: "usage", Method: "GET", Path: "/v1/usage/summary", Status: 200, Body: rs}
	}
	// The catalog read first numbers the model ids, as the rehearsal's
	// reads do, so a binding's id says which model it is.
	catalog := scenario.HTTPFrame{Step: "/v1/models u", Method: "GET", Path: "/v1/models", Status: 200,
		Body: []any{map[string]any{"id": "glm-5"}, map[string]any{"id": "opus"}, map[string]any{"id": "qwen-max"}}}
	tr := func(fs ...scenario.HTTPFrame) scenario.Transcript {
		return scenario.Transcript{HTTP: append([]scenario.HTTPFrame{catalog}, fs...), Streams: map[string][]scenario.SSEFrame{}}
	}
	a, b, c := row("100001", "model-a", 50, 2), row("100001", "model-b", 0, 3), row("100002", "model-c", 0, 1)
	tests := []struct {
		name     string
		old, new scenario.Transcript
		ok       bool
	}{
		{"bindings in another order", tr(providers("qwen-max", "glm-5", "opus")), tr(providers("opus", "qwen-max", "glm-5")), true},
		{"another binding", tr(providers("qwen-max", "glm-5")), tr(providers("qwen-max", "opus")), false},
		{"a binding saying another thing", tr(providers("qwen-max", "glm-5")), tr(providers("glm-5:openai", "qwen-max")), false},
		{"a binding missing", tr(providers("qwen-max", "glm-5")), tr(providers("qwen-max")), false},
		{"tied rows in another order", tr(usage(a, b, c)), tr(usage(a, c, b)), true},
		{"tied rows trading a count", tr(usage(a, b, c)), tr(usage(a, row("100001", "model-b", 0, 1), row("100002", "model-c", 0, 3))), false},
		{"rows out of total order", tr(usage(a, b, c)), tr(usage(b, a, c)), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report, ok, _ := judge(tc.old, tc.new)
			if ok != tc.ok {
				t.Fatalf("consistent = %v, want %v:\n%s", ok, tc.ok, report)
			}
		})
	}
}
