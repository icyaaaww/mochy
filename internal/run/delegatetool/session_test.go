package delegatetool

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
)

func TestSessionToolParameters(t *testing.T) {
	for _, tc := range []struct {
		tool     toolrt.Tool
		group    string
		fields   string
		required string
	}{
		{SendMessage{}, "delegation", "message summary to", "message to"},
		{ListSessions{}, "sessions", "cursor limit mode", ""},
		{ReadSession{}, "sessions", "cursor from_seq includeContext includeOutputs maxOutputCharsPerItem session_id to_seq turnLimit", "session_id"},
	} {
		if got := tc.tool.Traits().Group; got != tc.group {
			t.Fatalf("%T group = %q, want %q", tc.tool, got, tc.group)
		}
		info, err := tc.tool.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		sc, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(sc)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]json.RawMessage
			Required   []string
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		slices.Sort(schema.Required)
		if !slices.Equal(slices.Sorted(maps.Keys(schema.Properties)), strings.Fields(tc.fields)) || !slices.Equal(schema.Required, strings.Fields(tc.required)) {
			t.Fatalf("%s schema: %s", info.Name, data)
		}
	}
}

func TestMessageRefusalHasNoDelivery(t *testing.T) {
	catalog, err := toolsapp.RegisterTools(t.Context(), toolsapp.Deps{}, []toolrt.Tool{SendMessage{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"to":"self","message":"hello"}`, `{"to":"peer","message":" "}`, `{"message":"hello"}`} {
		got, err := catalog.Execute(t.Context(), toolrt.Invocation{Name: "SendMessage", Scope: toolrt.Scope{Branch: "self", Selection: tool.Selection{Mode: "agent", Groups: []string{"agent"}}}, Args: args})
		if err != nil || !got.IsError || got.Result == nil || len(got.Result.Parts) != 1 {
			t.Fatalf("refused call: %+v, %v", got, err)
		}
		var response map[string]any
		err = json.Unmarshal([]byte(got.Result.Parts[0].Text), &response)
		if err != nil || response["success"] != false || response["error"] == nil {
			t.Fatalf("refusal: %+v, %v", response, err)
		}
	}
}
