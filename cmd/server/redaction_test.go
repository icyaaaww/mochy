package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A start that fails after it read a credential must not print it: not on
// stderr, not in the log file. Every row names the text of its failure, so a
// row that fails before the credential is read (a config error, say) cannot
// pass for the check. A blob endpoint that carries credentials is refused by
// the rule it breaks, and its value stays out of the error.
func TestBootErrorsRedactSecrets(t *testing.T) {
	const secret = "test-secret-never-log"
	const endpointWithSecret = "https://svc-user:" + secret + "@store.example.com"
	// The root key and the channel key are only read once the stack is built,
	// which comes before the listener binds; a port someone else holds fails
	// the start at that last step.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	const bindFailure = "address already in use"
	for _, tc := range []struct {
		name    string
		args    []string
		env     map[string]string
		deploy  string
		failure string
	}{
		{name: "database", args: []string{"--dsn", "postgres://test:" + secret + "@127.0.0.1:1/mochy?connect_timeout=1"}, failure: "failed to connect to"},
		{name: "blob", args: []string{"--blob-url", "s3://bucket?secret_key=" + secret}, failure: "is not supported"},
		{name: "blob endpoint", args: []string{"--blob-url", "s3://bucket?endpoint=" + url.QueryEscape(endpointWithSecret)},
			failure: "s3: endpoint holds credentials"},
		{name: "presign endpoint", args: []string{"--blob-url", "s3://bucket", "--presign-endpoint", endpointWithSecret},
			failure: "s3: presign endpoint holds credentials"},
		// The password-bearing redis:// URL that fails to dial is TestRunHintBusRefused's, on PG.
		{name: "redis", args: []string{"--hint-bus-url", "nats://:" + secret + "@127.0.0.1:1"}, failure: "hint bus URL scheme"},
		{name: "root key", args: []string{"--listen", taken.Addr().String()}, env: map[string]string{"MOCHY_ROOT_KEY": secret}, failure: bindFailure},
		{name: "builtin password", args: []string{"--listen", taken.Addr().String()}, env: map[string]string{"MOCHY_PASSWORD": secret}, failure: bindFailure},
		{name: "channel", args: []string{"--listen", taken.Addr().String()}, failure: bindFailure,
			deploy: "eino:\n  channels:\n    - id: private\n      format: openai\n      base_url: https://example.com\n      api_key: " + secret + "\n"},
		{name: "otlp headers", args: []string{"--listen", taken.Addr().String(), "--otlp-endpoint", "http://127.0.0.1:4318",
			"--otlp-headers", "Authorization=Bearer%20" + secret}, failure: bindFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "server.log")
			args := []string{"--state-dir", dir, "--dsn", "sqlite:" + filepath.Join(dir, "db"), "--log-file", log}
			args = append(args, tc.args...)
			if tc.deploy != "" {
				path := filepath.Join(dir, "deploy.yaml")
				if err := os.WriteFile(path, []byte(tc.deploy), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--deploy-config", path)
			}
			var out, errout bytes.Buffer
			if exit := run(t.Context(), args, func(k string) string { return tc.env[k] }, &out, &errout); exit != 1 {
				t.Fatalf("exit %d: %s", exit, errout.String())
			}
			contents, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(contents), "ERROR") || !strings.Contains(string(contents), tc.failure) {
				t.Fatalf("log lacks the expected failure %q: %s", tc.failure, contents)
			}
			for name, text := range map[string]string{"stderr": errout.String(), "log": string(contents), "stdout": out.String()} {
				if strings.Contains(text, secret) {
					t.Errorf("%s contains credential", name)
				}
			}
		})
	}
}

// Invalid OTLP settings fail fast at config parse (exit 2) without echoing
// credentials or header values to stderr, stdout, or any log file.
func TestOTLPConfigErrorsRedactSecrets(t *testing.T) {
	const secret = "test-otlp-secret-never-log"
	for _, tc := range []struct {
		name    string
		args    []string
		env     map[string]string
		failure string
	}{
		{
			name:    "endpoint flag with credentials",
			args:    []string{"--otlp-endpoint", "http://u:" + secret + "@collector:4318"},
			failure: "otlp endpoint must not contain credentials",
		},
		{
			name:    "endpoint flag malformed URL with credentials",
			args:    []string{"--otlp-endpoint", "http://u:" + secret + "@bad host:4318"},
			failure: "invalid endpoint URL",
		},
		{
			name:    "OTEL traces endpoint env with credentials",
			env:     map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "https://u:" + secret + "@collector:4318/v1/traces"},
			failure: "otlp endpoint must not contain credentials",
		},
		{
			name:    "headers flag with malformed second pair",
			args:    []string{"--otlp-endpoint", "http://127.0.0.1:4318", "--otlp-headers", "Authorization=Bearer " + secret + ",badpair"},
			failure: "invalid header entry",
		},
		{
			name: "OTEL headers env with invalid percent-encoding",
			env: map[string]string{
				"OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318",
				"OTEL_EXPORTER_OTLP_HEADERS":  "Authorization=Bearer%20" + secret + "%ZZ",
			},
			failure: "invalid percent-encoding",
		},
		{
			name:    "unknown flag with OTLP header env does not leak default",
			args:    []string{"--unknown-flag"},
			env:     map[string]string{"MOCHY_OTLP_HEADERS": "Authorization=Bearer " + secret},
			failure: "flag provided but not defined",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "server.log")
			args := []string{"--state-dir", dir, "--dsn", "sqlite:" + filepath.Join(dir, "db"), "--log-file", logPath}
			args = append(args, tc.args...)
			var out, errout bytes.Buffer
			if exit := run(t.Context(), args, func(k string) string { return tc.env[k] }, &out, &errout); exit != 2 {
				t.Fatalf("exit %d, want 2: %s", exit, errout.String())
			}
			if !strings.Contains(errout.String(), tc.failure) {
				t.Fatalf("stderr lacks expected failure %q: %s", tc.failure, errout.String())
			}
			var logText string
			if contents, err := os.ReadFile(logPath); err == nil {
				logText = string(contents)
			}
			for name, text := range map[string]string{"stderr": errout.String(), "log": logText, "stdout": out.String()} {
				if strings.Contains(text, secret) {
					t.Errorf("%s contains OTLP credential", name)
				}
			}
		})
	}
}

// Startup logs (and any OTLP export warnings on shutdown) must redact query and
// fragment parameters carried on the configured OTLP endpoint URL.
func TestServerStartupLogRedactsOTLPEndpointQuery(t *testing.T) {
	const (
		querySecret = "otlp-query-secret-never-log"
		fragSecret  = "otlp-frag-secret-never-log"
	)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "server.log")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	pr, pw := io.Pipe()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		defer pw.Close()
		done <- run(ctx, []string{
			"--dsn", "sqlite:" + filepath.Join(dir, "db"),
			"--state-dir", filepath.Join(dir, "state"),
			"--listen", "127.0.0.1:0",
			"--log-file", logPath,
			"--otlp-endpoint", "http://127.0.0.1:1/v1/traces?api_key=" + querySecret + "#" + fragSecret,
			"--drain-probe-delay", "0s",
			"--drain-grace", "2s",
		}, func(string) string { return "" }, pw, &stderr)
	}()

	var stdout syncBuffer
	announced := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		if sc.Scan() {
			line := sc.Text()
			_, _ = stdout.Write([]byte(line + "\n"))
			announced <- line
		}
		_, _ = io.Copy(&stdout, pr)
	}()

	select {
	case <-announced:
	case code := <-done:
		t.Fatalf("server exited early with code %d:\n%s", code, stderr.String())
	case <-time.After(60 * time.Second):
		cancel()
		<-done
		t.Fatalf("timed out waiting for server boot:\n%s", stderr.String())
	}

	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("server exit code = %d, want 0:\n%s", code, stderr.String())
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logBytes)
	if !strings.Contains(logText, "server: serving") || !strings.Contains(logText, "otlp=http://127.0.0.1:1/v1/traces") {
		t.Fatalf("startup log missing redacted otlp endpoint:\n%s", logText)
	}
	for name, text := range map[string]string{"stderr": stderr.String(), "log": logText, "stdout": stdout.String()} {
		for _, secret := range []string{querySecret, fragSecret, "api_key"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s leaked %q:\n%s", name, secret, text)
			}
		}
	}
}
