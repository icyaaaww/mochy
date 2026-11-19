package toolrt

import (
	"fmt"

	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
)

// Params is the parameter schema of a tool built from params: eino's own
// JSON Schema for them, with every object level closed (additionalProperties
// false), as eino's struct reflection closes them. A strict model then
// rejects an argument the tool does not declare instead of the tool
// silently ignoring it. Every tool builds its parameters here.
func Params(params map[string]*schema.ParameterInfo) *schema.ParamsOneOf {
	return schema.NewParamsOneOfByJSONSchema(Schema(params))
}

// Schema is Params' JSON Schema, for a tool that adds a keyword
// ParameterInfo cannot express before it wraps the schema itself.
func Schema(params map[string]*schema.ParameterInfo) *jsonschema.Schema {
	js, err := schema.NewParamsOneOfByParams(params).ToJSONSchema()
	if err != nil {
		// eino converts params without failing; a tool's schema is fixed
		// at build time, so this is a programming error.
		panic(fmt.Sprintf("toolrt: tool parameters: %v", err))
	}
	closeObjects(js)
	return js
}

// closeObjects closes s and every object below it. Params' schemas nest
// only through properties and array items.
func closeObjects(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Type == string(schema.Object) {
		s.AdditionalProperties = jsonschema.FalseSchema
	}
	if s.Properties != nil {
		for p := s.Properties.Oldest(); p != nil; p = p.Next() {
			closeObjects(p.Value)
		}
	}
	closeObjects(s.Items)
}
