package toolrt_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/toolrt"
)

func sample() map[string]*schema.ParameterInfo {
	leaf := &schema.ParameterInfo{Type: schema.Object, SubParams: map[string]*schema.ParameterInfo{
		"label": {Type: schema.String, Desc: "shown", Required: true},
	}}
	return map[string]*schema.ParameterInfo{
		"path":  {Type: schema.String, Desc: "a file", Required: true},
		"mode":  {Type: schema.String, Enum: []string{"a", "b"}},
		"tags":  {Type: schema.Array, ElemInfo: &schema.ParameterInfo{Type: schema.String}},
		"opts":  {Type: schema.Object, SubParams: map[string]*schema.ParameterInfo{"deep": {Type: schema.Object, SubParams: map[string]*schema.ParameterInfo{"n": {Type: schema.Integer}}}}},
		"items": {Type: schema.Array, Required: true, ElemInfo: leaf},
		"grid":  {Type: schema.Array, ElemInfo: &schema.ParameterInfo{Type: schema.Array, ElemInfo: leaf}},
		"empty": {Type: schema.Object},
	}
}

func asMap(t *testing.T, p *schema.ParamsOneOf) map[string]any {
	t.Helper()
	js, err := p.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(js)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func at(m map[string]any, path ...string) map[string]any {
	for _, k := range path {
		m = m[k].(map[string]any)
	}
	return m
}

// Params is eino's schema for the same params with additionalProperties
// false on every object, at any depth, and nothing else changed.
func TestParamsClosesEveryObject(t *testing.T) {
	want := asMap(t, schema.NewParamsOneOfByParams(sample()))
	for _, path := range [][]string{
		{},
		{"properties", "opts"},
		{"properties", "opts", "properties", "deep"},
		{"properties", "items", "items"},
		{"properties", "grid", "items", "items"},
		{"properties", "empty"},
	} {
		at(want, path...)["additionalProperties"] = false
	}
	got := asMap(t, toolrt.Params(sample()))
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("Params:\n%s\nwant:\n%s", g, w)
	}
}

// A tool without parameters is a closed empty object.
func TestParamsEmpty(t *testing.T) {
	got := asMap(t, toolrt.Params(map[string]*schema.ParameterInfo{}))
	if got["type"] != "object" || got["additionalProperties"] != false {
		t.Fatalf("Params({}) = %v", got)
	}
}
