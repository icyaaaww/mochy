package kernel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const plain = "sk-PLAIN-value"

type exported struct{ Key Secret }

type unexported struct{ key Secret }

func TestSecretNeverRendersPlaintext(t *testing.T) {
	s := NewSecret(plain)
	verbs := []string{"%s", "%q", "%v", "%+v", "%#v", "%x", "%X", "%d", "%T"}
	values := []struct {
		name string
		v    any
	}{
		{"direct", s},
		{"pointer", &s},
		{"exported field", exported{Key: s}},
		{"unexported field", unexported{key: s}},
		{"slice", []Secret{s}},
		{"map", map[string]Secret{"k": s}},
	}
	for _, val := range values {
		for _, verb := range verbs {
			if got := fmt.Sprintf(verb, val.v); strings.Contains(got, plain) {
				t.Errorf("%s %s = %q, leaks plaintext", val.name, verb, got)
			}
		}
	}
	if got := fmt.Errorf("call failed: %s / %v", exported{Key: s}, unexported{key: s}).Error(); strings.Contains(got, plain) {
		t.Errorf("fmt.Errorf = %q, leaks plaintext", got)
	}
}

func TestSecretRedactedRenderings(t *testing.T) {
	s := NewSecret(plain)
	tests := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"String", func() (string, error) { return s.String(), nil }, "[REDACTED]"},
		{"GoString", func() (string, error) { return s.GoString(), nil }, "[REDACTED]"},
		{"%s", func() (string, error) { return fmt.Sprintf("%s", s), nil }, "[REDACTED]"},
		{"%q", func() (string, error) { return fmt.Sprintf("%q", s), nil }, "[REDACTED]"},
		{"%#v", func() (string, error) { return fmt.Sprintf("%#v", s), nil }, "[REDACTED]"},
		{"%x", func() (string, error) { return fmt.Sprintf("%x", s), nil }, "[REDACTED]"},
		{"json", func() (string, error) { b, err := json.Marshal(s); return string(b), err }, `"[REDACTED]"`},
		{"json field", func() (string, error) { b, err := json.Marshal(exported{Key: s}); return string(b), err }, `{"Key":"[REDACTED]"}`},
		{"text", func() (string, error) { b, err := s.MarshalText(); return string(b), err }, "[REDACTED]"},
		{"slog", func() (string, error) { return s.LogValue().String(), nil }, "[REDACTED]"},
	}
	for _, tt := range tests {
		got, err := tt.got()
		if err != nil || got != tt.want {
			t.Errorf("%s = %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
}

func TestSecretSlogHandlers(t *testing.T) {
	s := NewSecret(plain)
	var buf bytes.Buffer
	for _, h := range []slog.Handler{slog.NewTextHandler(&buf, nil), slog.NewJSONHandler(&buf, nil)} {
		l := slog.New(h)
		l.Info("call", "key", s, "cfg", exported{Key: s}, "ptr", &s)
		l.Info("group", slog.Group("g", slog.Any("key", s)))
	}
	out := buf.String()
	if strings.Contains(out, plain) {
		t.Fatalf("slog output leaks plaintext: %s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("slog output lacks [REDACTED]: %s", out)
	}
}

func TestSecretReveal(t *testing.T) {
	tests := []struct {
		name string
		s    Secret
		want string
	}{
		{"value", NewSecret(plain), plain},
		{"empty", NewSecret(""), ""},
		{"zero", Secret{}, ""},
	}
	for _, tt := range tests {
		if got := tt.s.Reveal(); got != tt.want {
			t.Errorf("%s Reveal = %q, want %q", tt.name, got, tt.want)
		}
	}
}
