package kernel

import (
	"encoding/json"
	"testing"
)

func TestSanitizeJSON(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"no NUL", `{"text":"hello"}`, `{"text":"hello"}`},
		{"single NUL escape", `{"text":"hi\u0000there"}`, `{"text":"hi` + "�" + `there"}`},
		{"multiple NUL escapes", `{"a":"\u0000","b":"x\u0000y\u0000z"}`,
			`{"a":"` + "�" + `","b":"x` + "�" + "y�" + `z"}`},
		{"literal backslash-u0000 text", `{"text":"a\\u0000b"}`, `{"text":"a\\u0000b"}`},
		{"NUL after an escaped backslash", `{"text":"\\\u0000"}`, `{"text":"\\` + "�" + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(SanitizeJSON([]byte(tt.in))); got != tt.want {
				t.Errorf("SanitizeJSON(%s) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeJSONMarshalled(t *testing.T) {
	type doc struct {
		Text string `json:"text"`
	}
	tests := []struct {
		name, in, want string
	}{
		{"NUL byte", "hello\x00world", "hello�world"},
		{"literal escape text", `use "\u0000" to mean NUL`, `use "\u0000" to mean NUL`},
	}
	for _, tt := range tests {
		b, err := json.Marshal(doc{Text: tt.in})
		if err != nil {
			t.Fatal(err)
		}
		var out doc
		if err := json.Unmarshal(SanitizeJSON(b), &out); err != nil || out.Text != tt.want {
			t.Errorf("%s: got %q, %v; want %q", tt.name, out.Text, err, tt.want)
		}
	}
}

func TestSanitizeText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"a\x00b\x00", "a�b�"},
		{`a\u0000b`, `a\u0000b`},
	}
	for _, tt := range tests {
		if got := SanitizeText(tt.in); got != tt.want {
			t.Errorf("SanitizeText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
