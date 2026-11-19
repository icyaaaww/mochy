package kit

import (
	"encoding/json"
	"testing"
)

// Ports the parse half of TestParseRunAgentContent_ErrorCodes: only a part
// array, and an s3_key that is empty or unsafe is invalid_content_format,
// one outside the caller's prefix forbidden (old ValidateS3KeyAccess).
func TestParseContentErrorCodes(t *testing.T) {
	cases := []struct {
		name, raw, code, text string
	}{
		{"number", `123`, CodeInvalidContent, ""},
		{"bare string", `"hello"`, CodeInvalidContent, ""},
		{"object", `{"type":"text"}`, CodeInvalidContent, ""},
		{"unknown part", `[{"type":"unknown"}]`, CodeUnsupportedPart, ""},
		{"empty s3Key", `[{"type":"s3_key","s3Key":" ","mimeType":"image/png"}]`, CodeInvalidContent, ""},
		{"s3_key traversal", `[{"type":"s3_key","s3Key":"u/../etc/passwd","mimeType":"image/png"}]`, CodeInvalidContent, ""},
		{"s3_key absolute", `[{"type":"s3_key","s3Key":"/u/a.png","mimeType":"image/png"}]`, CodeInvalidContent, ""},
		{"s3_key of another user", `[{"type":"s3_key","s3Key":"u/u10/a.png","mimeType":"image/png"}]`, CodeForbidden, ""},
		{"binary and s3 parts", `[{"type":"text","text":"a"},{"type":"binary","mimeType":"image/png","data":"aGk="},` +
			`{"type":"s3_key","s3Key":"u/u1/a.png","mimeType":"IMAGE/PNG"}]`, "", "a"},
		{"empty", ``, "", ""},
		{"null", `null`, "", ""},
		{"empty array", `[]`, "", ""},
		// Joined as run joins text parts, compat keeping no rule of its own; the old parser wrote "ab".
		{"text parts", `[{"type":"text","text":"a"},{"type":"TEXT","text":"b"}]`, "", "a\n\nb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, _, err := parseContent(json.RawMessage(c.raw), "u1")
			if c.code == "" {
				if err != nil || text != c.text {
					t.Fatalf("parseContent = %q, %v; want %q", text, err, c.text)
				}
				return
			}
			ie, ok := AsInput(err)
			if !ok || ie.Code != c.code {
				t.Fatalf("parseContent err = %v, want code %s", err, c.code)
			}
		})
	}
}

// Ports TestParseRunAgentMessage_TextOnlyPartsUseContent and the role rule.
func TestParseMessage(t *testing.T) {
	cases := []struct{ role, want string }{
		{"user", "user"}, {"USER", "user"}, {" Assistant ", "assistant"}, {"system", "system"},
		{"tool", "tool"}, {"developer", "user"}, {"", "user"},
	}
	for _, c := range cases {
		m, err := ParseMessage(InputMessage{Role: c.role, Content: json.RawMessage(`[{"type":"text","text":"hi"}]`)}, "u1")
		if err != nil || string(m.Role) != c.want || m.Text != "hi" || m.HasImage() {
			t.Fatalf("role %q: %+v, %v; want role %s content hi", c.role, m, err, c.want)
		}
	}
}
