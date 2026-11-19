package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// import-v0 -write-root-key writes the old key in hex and nothing else:
// the configured key, else sha256 of the DSN the old server was given;
// without the old database's DSN, or with a key that is not 64 hex
// digits, it is a configuration error.
func TestImportV0Args(t *testing.T) {
	dir := t.TempDir()
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	run1 := func(args []string, kv map[string]string) (int, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), append([]string{"import-v0"}, args...), env(kv), &out, &errb)
		return code, errb.String()
	}
	key := filepath.Join(dir, "root-key")
	dsn := "postgres://u:p@old/db?sslmode=disable"
	if code, e := run1([]string{"-write-root-key", key}, map[string]string{V0DSNEnv: dsn}); code != 0 {
		t.Fatalf("exit %d: %s", code, e)
	}
	sum := sha256.Sum256([]byte(dsn))
	if b, err := os.ReadFile(key); err != nil || strings.TrimSpace(string(b)) != hex.EncodeToString(sum[:]) {
		t.Fatalf("root key %q, %v", b, err)
	}
	if fi, _ := os.Stat(key); fi.Mode().Perm() != 0o600 {
		t.Fatalf("root key mode %v", fi.Mode())
	}
	other := filepath.Join(dir, "of-key")
	given := strings.Repeat("ab", 32)
	if code, _ := run1([]string{"-write-root-key", other}, map[string]string{V0SecretEnv: given}); code != 0 {
		t.Fatal("a configured key")
	}
	if b, _ := os.ReadFile(other); strings.TrimSpace(string(b)) != given {
		t.Fatalf("the configured key in hex: %q", b)
	}
	derived := filepath.Join(dir, "derived")
	run1([]string{"-write-root-key", derived}, map[string]string{V0DSNEnv: "postgres://copy/db", V0DerivedFromEnv: dsn})
	if b, _ := os.ReadFile(derived); strings.TrimSpace(string(b)) != hex.EncodeToString(sum[:]) {
		t.Fatalf("the key of the DSN the old server had: %q", b)
	}
	if code, e := run1(nil, map[string]string{}); code != 2 || !strings.Contains(e, V0DSNEnv) {
		t.Fatalf("no DSN: exit %d %s", code, e)
	}
	if code, _ := run1(nil, map[string]string{V0DSNEnv: dsn, V0SecretEnv: "short"}); code != 2 {
		t.Fatalf("a bad key: exit %d", code)
	}
	if code, _ := run1([]string{"-no-such-flag"}, map[string]string{V0DSNEnv: dsn}); code != 2 {
		t.Fatalf("an unknown flag: exit %d", code)
	}
}

// The old system wrote its images and memory files to the bucket without
// the digest metadata this server's own objects carry; the import reads them as
// stored, and a missing key is a missing image, not a failure.
func TestImportV0ReadsOldObjects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/bkt/u/1/images/uploaded/a.png" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "old bytes")
	}))
	defer srv.Close()
	t.Setenv("AWS_ACCESS_KEY_ID", "k")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "s")
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	blobs, err := v0Blobs(t.Context(), "s3://bkt?region=us-east-005&endpoint="+url.QueryEscape(srv.URL)+"&s3ForcePathStyle=true")
	if err != nil {
		t.Fatal(err)
	}
	b, err := blobs.Get(t.Context(), "u/1/images/uploaded/a.png")
	if err != nil || string(b) != "old bytes" {
		t.Fatalf("old object: %q, %v", b, err)
	}
	if _, err := blobs.Get(t.Context(), "u/1/images/uploaded/gone.png"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing object: %v", err)
	}
}

// The production config turns the runner on; an import runs no command,
// so it plans without the sandbox and goes on to the old database (here
// one that refuses the connection) instead of refusing the plan.
func TestImportV0RunnerConfig(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(deploy, []byte("runner:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	args := []string{"import-v0", "--", "--form=single", "--dsn", "sqlite:" + filepath.Join(dir, "db"),
		"--state-dir", filepath.Join(dir, "state"), "--deploy-config", deploy}
	env := map[string]string{V0DSNEnv: "postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=5"}
	code := run(context.Background(), args, func(k string) string { return env[k] }, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "old database") {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}
