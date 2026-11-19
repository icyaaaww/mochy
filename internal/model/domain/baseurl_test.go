package domain

import (
	"errors"
	"testing"
)

// Ported from the old ValidateProviderBaseURL tests, plus the link-local
// forms of decision M39.
func TestParseBaseURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string // "" with ok=true means the SDK default
		ok   bool
	}{
		{"empty", "", "", true},
		{"blank", "   ", "", true},
		{"https", "https://api.openai.com/v1", "https://api.openai.com/v1", true},
		{"https port", "https://example.com:8443/api", "https://example.com:8443/api", true},
		{"trailing slash", "https://openrouter.ai/api/v1/", "https://openrouter.ai/api/v1", true},
		{"http", "http://my-provider.example.com/v1", "http://my-provider.example.com/v1", true},
		{"localhost", "http://localhost:11434", "http://localhost:11434", true},
		{"loopback", "http://127.0.0.1:11434", "http://127.0.0.1:11434", true},
		{"private 10/8", "http://10.0.0.5:8080/v1", "http://10.0.0.5:8080/v1", true},
		{"private 172.16/12", "http://172.16.0.100:11434", "http://172.16.0.100:11434", true},
		{"private 192.168", "http://192.168.1.2", "http://192.168.1.2", true},
		{"ipv6 loopback", "http://[::1]:11434/v1", "http://[::1]:11434/v1", true},
		{"public ipv4", "http://8.8.8.8/v1", "http://8.8.8.8/v1", true},
		{"public ipv6", "http://[2606:4700::1]/v1", "http://[2606:4700::1]/v1", true},
		{"file scheme", "file:///etc/passwd", "", false},
		{"ftp scheme", "ftp://example.com", "", false},
		{"javascript scheme", "javascript:alert(1)", "", false},
		{"no scheme", "example.com/v1", "", false},
		{"metadata", "http://169.254.169.254/latest/meta-data/", "", false},
		{"link-local v4", "http://169.254.0.1/", "", false},
		{"mapped metadata", "http://[::ffff:169.254.169.254]/", "", false},
		{"mapped metadata hex", "http://[::ffff:a9fe:a9fe]/", "", false},
		{"link-local v6", "http://[fe80::1]/", "", false},
		{"link-local v6 zoned", "http://[fe80::1%25en0]/", "", false},
		{"link-local multicast v6", "http://[ff02::1]/", "", false},
		{"link-local multicast v4", "http://224.0.0.1/", "", false},
		{"empty host", "https://", "", false},
		{"empty host path", "http:///v1", "", false},
		{"query", "https://h/v1?x=1", "", false},
		{"fragment", "https://h/v1#x", "", false},
		{"userinfo", "https://u:p@h/v1", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseBaseURL(c.raw)
			if !c.ok {
				if !errors.Is(err, ErrInvalidBaseURL) {
					t.Fatalf("ParseBaseURL(%q) = %q, %v; want ErrInvalidBaseURL", c.raw, got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("ParseBaseURL(%q) = %q, %v; want %q", c.raw, got, err, c.want)
			}
		})
	}
}

func TestChannelEndpointRejectsMetadataOnCreateAndUpdate(t *testing.T) {
	const metadata = "http://169.254.169.254/"
	if _, err := NewChannel("ch1", alice, "n", metadata, FormatOpenAI, server, sealed, nil); !errors.Is(err, ErrInvalidBaseURL) {
		t.Fatalf("create with metadata URL: err = %v, want ErrInvalidBaseURL", err)
	}
	ch, err := NewChannel("ch1", alice, "n", "", FormatOpenAI, server, sealed, nil)
	if err != nil {
		t.Fatalf("create with empty URL: %v", err)
	}
	if ch.BaseURL() != "" {
		t.Fatalf("BaseURL = %q, want empty", ch.BaseURL())
	}
	ch.MarkSaved()
	if err := ch.SetEndpoint(metadata, FormatOpenAI, nil); !errors.Is(err, ErrInvalidBaseURL) {
		t.Fatalf("update to metadata URL: err = %v, want ErrInvalidBaseURL", err)
	}
	if len(ch.Events()) != 0 {
		t.Fatalf("rejected update recorded %v", ch.Events())
	}
	if err := ch.SetEndpoint("https://h/v1", FormatOpenAI, nil); err != nil {
		t.Fatal(err)
	}
	if err := ch.SetEndpoint("  ", FormatOpenAI, nil); err != nil || ch.BaseURL() != "" {
		t.Fatalf("update to empty: err=%v BaseURL=%q", err, ch.BaseURL())
	}
}
