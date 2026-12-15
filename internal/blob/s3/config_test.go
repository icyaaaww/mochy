package s3

import (
	"net/url"
	"strings"
	"testing"
)

// The old storage.blob_url names keep working: gocloud's s3:// parameters
// the old deployments used, with both path-style spellings.
func TestParseURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want location
	}{
		{"region only", "s3://bkt?region=us-east-1", location{bucket: "bkt", region: "us-east-1"}},
		{"old minio form", "s3://devops-files?region=us-east-1&endpoint=http://localhost:9000&s3ForcePathStyle=true",
			location{bucket: "devops-files", region: "us-east-1", endpoint: "http://localhost:9000", pathStyle: true}},
		{"use_path_style", "s3://bkt?endpoint=https%3A%2F%2Fs3.example.com&use_path_style=1",
			location{bucket: "bkt", endpoint: "https://s3.example.com", pathStyle: true}},
		{"path style off", "s3://bkt?use_path_style=false", location{bucket: "bkt"}},
		{"prefix", "s3://bkt?prefix=p/", location{bucket: "bkt", prefix: "p/"}},
		{"prefix without slash", "s3://bkt?prefix=tenant-a", location{bucket: "bkt", prefix: "tenant-a"}},
		{"profile", "s3://bkt?profile=prod", location{bucket: "bkt", profile: "prod"}},
		{"hostname_immutable is the SDK's default", "s3://bkt?endpoint=http://h:9000&hostname_immutable=true",
			location{bucket: "bkt", endpoint: "http://h:9000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseURL(tt.raw)
			if err != nil {
				t.Fatalf("parseURL(%q): %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("parseURL(%q) = %+v, want %+v", tt.raw, got, tt.want)
			}
		})
	}
}

// A URL the provider cannot honour fails to open, as gocloud's opener
// refused an unknown parameter, rather than running with part of it.
func TestParseURLRejects(t *testing.T) {
	tests := []struct{ name, raw, want string }{
		{"other scheme", "file:///var/blob", "scheme"},
		{"no bucket", "s3://?region=us-east-1", "bucket"},
		{"bucket with a path", "s3://bkt/dir?region=us-east-1", "path"},
		{"credentials in the URL", "s3://key:secret@bkt", "credentials"},
		{"bad path style", "s3://bkt?use_path_style=maybe", "use_path_style"},
		{"bad hostname_immutable", "s3://bkt?hostname_immutable=maybe", "hostname_immutable"},
		{"relative endpoint", "s3://bkt?endpoint=localhost:9000", "endpoint"},
		{"endpoint with a query", "s3://bkt?endpoint=http%3A%2F%2Fh%3Fa%3Db", "endpoint"},
		{"unsupported parameter", "s3://bkt?dualstack=true", "dualstack"},
		{"repeated parameter", "s3://bkt?region=a&region=b", "region"},
		{"not a URL", "s3://bkt?%zz", "parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseURL(tt.raw)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("parseURL(%q) = %v, want an error naming %q", tt.raw, err, tt.want)
			}
			if strings.Contains(tt.raw, "secret") && strings.Contains(err.Error(), "secret") {
				t.Fatalf("error %q repeats the URL's credentials", err)
			}
		})
	}
}

func TestPresignPublicOriginConfig(t *testing.T) {
	for _, raw := range []string{"", "https://files.example.com", "https://files.example.com:8443/", "https://[2001:db8::1]/"} {
		if got, err := parsePublicOrigin(raw); err != nil || got != strings.TrimSuffix(raw, "/") {
			t.Errorf("parsePublicOrigin(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"secret.example.com", "http://secret.example.com", "https://", "https://:443", "https://secret@files.example.com",
		"https://files.example.com/secret", "https://secret.example.com/%2F", "https://secret.example.com//",
		"https://files.example.com?key=secret", "https://files.example.com#secret", "https://secret.example.com?", "https://secret.example.com#",
		"https://secret.example.com:", "https://secret.example.com:0", "https://secret.example.com:65536", "https://files.example.com:secret",
		"https://[secret]", "https://secret..example.com", "https://secret.example.com/%zz",
	} {
		_, err := New(t.Context(), Config{URL: "s3://bkt", PresignPublicOrigin: raw})
		if err == nil || !strings.Contains(err.Error(), "presign public origin") || strings.Contains(err.Error(), "secret") {
			t.Errorf("public origin %q: want a redacted configuration error, got %v", raw, err)
		}
	}
}

func TestParsePresignEndpoint(t *testing.T) {
	for _, ok := range []string{"", "https://oss.example.com", "http://127.0.0.1:9000", "https://cdn.example.com/s3"} {
		if err := checkEndpoint("presign endpoint", ok); err != nil {
			t.Errorf("checkEndpoint(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"oss.example.com", "ftp://h", "https://", "https://h?x=1", "https://h#f"} {
		if err := checkEndpoint("presign endpoint", bad); err == nil {
			t.Errorf("checkEndpoint(%q) accepted", bad)
		}
	}
}

// A refused endpoint names the rule it broke, never its value: the value may
// carry a credential, and the error reaches the boot log. Every spelling of a
// secret, in the userinfo or anywhere else a parser may put it, stays out.
func TestEndpointErrorsNameTheRuleNotTheValue(t *testing.T) {
	const secret, user = "test-secret-never-log", "svc-user"
	tests := []struct{ name, raw, rule string }{
		{"user and password", "https://" + user + ":" + secret + "@store.example.com", "credentials"},
		{"password only", "https://:" + secret + "@store.example.com", "credentials"},
		{"token as the user", "https://" + secret + "@store.example.com", "credentials"},
		{"credentials with a path", "https://" + user + ":" + secret + "@store.example.com/bucket", "credentials"},
		{"credentials and no host", "https://" + user + ":" + secret + "@", "host"},
		{"credentials on another scheme", "ftp://" + user + ":" + secret + "@store.example.com", "scheme"},
		{"credentials without slashes", user + ":" + secret + "@store.example.com", "scheme"},
		{"credentials without an at sign", "https://" + user + ":" + secret, "valid URL"},
		{"secret as the port", "https://store.example.com:" + secret, "valid URL"},
		{"space in the userinfo", "https://" + user + ":" + secret + " x@store.example.com", "valid URL"},
		{"bad escape in the userinfo", "https://" + user + ":" + secret + "%zz@store.example.com", "valid URL"},
		{"control byte after the secret", "https://" + user + ":" + secret + "@store.example.com/\x00", "valid URL"},
		{"secret in the query", "https://store.example.com?token=" + secret, "query or fragment"},
		{"secret in the fragment", "https://store.example.com#" + secret, "query or fragment"},
		{"secret as the whole value", secret, "scheme"},
	}
	for _, tt := range tests {
		check := func(t *testing.T, err error) {
			t.Helper()
			if err == nil {
				t.Fatalf("endpoint %q accepted", tt.raw)
			}
			msg := err.Error()
			for _, leak := range []string{secret, user, tt.raw} {
				if strings.Contains(msg, leak) {
					t.Errorf("error %q repeats %q", msg, leak)
				}
			}
			if !strings.Contains(msg, tt.rule) {
				t.Errorf("error %q does not name the broken rule %q", msg, tt.rule)
			}
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Run("checkEndpoint", func(t *testing.T) { check(t, checkEndpoint("endpoint", tt.raw)) })
			t.Run("blob URL", func(t *testing.T) {
				_, err := parseURL("s3://bkt?endpoint=" + url.QueryEscape(tt.raw))
				check(t, err)
			})
			t.Run("presign endpoint", func(t *testing.T) {
				_, err := New(t.Context(), Config{URL: "s3://bkt", PresignEndpoint: tt.raw})
				check(t, err)
			})
		})
	}
}
