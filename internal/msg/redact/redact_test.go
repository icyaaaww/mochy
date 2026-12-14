package redact_test

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/redact"
)

// Credentials are redacted wherever they appear: a provider key as a whole,
// to its last character, and a value after a credential-looking name. The
// key fixtures are assembled so the repository holds no key-shaped literal.
func TestSecretsRedactsCommonCredentials(t *testing.T) {
	body := "Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	for _, key := range []string{
		"sk-" + "1234567890abcdefghij",
		"sk-" + "proj-" + body + "_-x",
		"AKIA" + "IOSFODNN7EXAMPLE",
		"ghp_" + "1234567890abcdefghij",
		"github_" + "pat_" + body[:22] + "_" + body,
		"xo" + "xb-" + "1234-5678-" + body,
		"AI" + "za" + body + "a_-", // exactly 35 characters after the prefix
	} {
		if got := redact.Secrets("key " + key + " end"); got != "key [REDACTED_SECRET] end" {
			t.Errorf("%s…: %q", key[:6], got)
		}
	}
	in := strings.Join([]string{
		"Authorization: Bearer " + "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"key=" + "sk-" + "1234567890abcdefghij",
		"aws=" + "AKIA" + "IOSFODNN7EXAMPLE",
		`password="supersecretvalue"`,
		`{"api_key":"jsonsecret123456","token": "jsontoken98765432"}`,
		"gh=" + "ghp_" + "1234567890abcdefghij",
		"plain=hello",
	}, "\n")
	out := redact.Secrets(in)
	for _, leak := range []string{"eyJhbGci", "1234567890abcdefghij", "IOSFODNN7EXAMPLE", "supersecretvalue", "jsonsecret123456", "jsontoken98765432"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leaked %q in %q", leak, out)
		}
	}
	if !strings.Contains(out, `"api_key":"[REDACTED_SECRET]"`) || !strings.Contains(out, `"token": "[REDACTED_SECRET]"`) {
		t.Fatalf("JSON-quoted keys not redacted cleanly: %q", out)
	}
	if !strings.Contains(out, "plain=hello") || !strings.Contains(out, "[REDACTED_SECRET]") {
		t.Fatalf("unexpected redacted output: %q", out)
	}
	if !redact.IsSensitiveKey("api_key") || !redact.IsSensitiveKey("authToken_token") || redact.IsSensitiveKey("session_id") {
		t.Fatal("IsSensitiveKey classification mismatch")
	}
}

func TestTruncatedPreviewRedactsTailPrefixes(t *testing.T) {
	cases := []struct {
		in   string
		leak string
	}{
		{in: "please check " + "sk-" + "Ab3dEf6h", leak: "Ab3dEf6h"},
		{in: "sk-" + "123456789012...", leak: "123456789012"},
		{in: "Authorization: Bearer eyJhbG", leak: "eyJhbG"},
		{in: "Bearer eyJhbGci...", leak: "eyJhbGci"},
		{in: "password=甲乙丙丁", leak: "甲乙丙丁"},
		{in: "password=甲乙丙丁…", leak: "甲乙丙丁"},
		{in: "ghp_123456", leak: "123456"},
	}
	for _, tc := range cases {
		out := redact.TruncatedPreview(tc.in)
		if strings.Contains(out, tc.leak) || !strings.Contains(out, "[REDACTED_SECRET]") {
			t.Fatalf("TruncatedPreview(%q) = %q, leaked %q", tc.in, out, tc.leak)
		}
	}
	for _, benign := range []string{"ordinary preview text", "hello world foo..."} {
		if got := redact.TruncatedPreview(benign); got != benign {
			t.Fatalf("ordinary text %q modified: %q", benign, got)
		}
	}
}

func TestEndsWithPotentialSecret(t *testing.T) {
	for _, yes := range []string{
		"prefix " + "sk-" + "Ab3dEf",
		"prefix " + "sk-",
		"Authorization: Bearer ",
		"password=甲乙丙丁",
		`password="`,
	} {
		if !redact.EndsWithPotentialSecret(yes) {
			t.Errorf("EndsWithPotentialSecret(%q) = false, want true", yes)
		}
	}
	for _, no := range []string{
		"",
		"你好世界",
		"hello world",
		"prefix " + "sk-" + "Ab3dEf\n",
		`password="done" trailing`,
	} {
		if redact.EndsWithPotentialSecret(no) {
			t.Errorf("EndsWithPotentialSecret(%q) = true, want false", no)
		}
	}
}
