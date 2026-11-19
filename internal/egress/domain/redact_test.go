package domain

import (
	"strings"
	"testing"
)

// A recorded URL keeps no userinfo and no credential-like query value.
func TestRedactURL(t *testing.T) {
	got := RedactURL("https://user:pw@api.example.test/v1/chat?key=s&api_token=t&alt=sse")
	if strings.Contains(got, "pw") || strings.Contains(got, "key=s&") || strings.HasSuffix(got, "token=t") || !strings.Contains(got, "alt=sse") ||
		strings.Count(got, "redacted") != 2 {
		t.Fatalf("redacted %q", got)
	}
	if RedactURL("") != "" || RedactURL("http://[::1") != "[invalid URL]" {
		t.Fatal("empty or unparseable URL")
	}
}
