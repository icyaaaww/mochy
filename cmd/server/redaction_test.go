package main

import (
	"bytes"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{name: "channel", args: []string{"--listen", taken.Addr().String()}, failure: bindFailure,
			deploy: "eino:\n  channels:\n    - id: private\n      format: openai\n      base_url: https://example.com\n      api_key: " + secret + "\n"},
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
