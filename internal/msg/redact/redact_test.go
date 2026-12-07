package redact_test

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/redact"
)

func TestSecretsRedactsCommonCredentials(t *testing.T) {
	in := strings.Join([]string{
		"Authorization: Bearer " + "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"key=" + "sk-" + "1234567890abcdefghij",
		"aws=" + "AKIA" + "IOSFODNN7EXAMPLE",
		`password="supersecretvalue"`,
		"gh=" + "ghp_" + "1234567890abcdefghij",
		"plain=hello",
	}, "\n")
	out := redact.Secrets(in)
	for _, leak := range []string{"eyJhbGci", "1234567890abcdefghij", "IOSFODNN7EXAMPLE", "supersecretvalue"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leaked %q in %q", leak, out)
		}
	}
	if !strings.Contains(out, "plain=hello") || !strings.Contains(out, "[REDACTED_SECRET]") {
		t.Fatalf("unexpected redacted output: %q", out)
	}
}
