package main

import (
	"bytes"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// TestSmokeRedisPostgres: with a hint bus URL on PG the server carries its
// Hints over Redis: it serves, subscribes its instance's channel and names
// the transport in the startup summary.
func TestSmokeRedisPostgres(t *testing.T) {
	t.Parallel()
	m := miniredis.RunT(t)
	smoke(t, matrix.PGDatabase(t), t.TempDir(), smokeRun{
		args:   []string{"--hint-bus-url", "redis://" + m.Addr() + "/0"},
		logged: []string{"hints=redis", "blob=localfs"},
		step: func(t *testing.T, _, _ string) {
			chs := m.PubSubChannels("mochy:hints:*")
			if len(chs) != 1 {
				t.Fatalf("subscribed channels %v, want the instance's one", chs)
			}
		},
	})
}

// TestRunHintBusRefused: a Redis that cannot be reached fails the boot, as
// a blob store that cannot be opened does; so do a hint bus on SQLite,
// which no second process can open, and a URL of another scheme. The
// error never repeats the URL's password.
func TestRunHintBusRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := "redis://:s3cret@" + l.Addr().String() + "/0"
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, tt := range []struct {
		name, dsn, url, want string
	}{
		{"unreachable", "pg", gone, "redisbus"},
		{"on sqlite", "sqlite:" + filepath.Join(dir, "db"), "redis://127.0.0.1:1/0", "hint bus redis"},
		{"other scheme", "sqlite:" + filepath.Join(dir, "db"), "nats://:s3cret@h:4222", "hint bus URL scheme"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dsn := tt.dsn
			if dsn == "pg" {
				dsn = matrix.PGDatabase(t)
			}
			var stdout, stderr bytes.Buffer
			args := []string{"--state-dir", t.TempDir(), "--dsn", dsn, "--hint-bus-url", tt.url}
			if got := run(t.Context(), args, func(string) string { return "" }, &stdout, &stderr); got != 1 {
				t.Fatalf("exit = %d, want 1\n%s", got, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.want) || strings.Contains(stderr.String(), "s3cret") {
				t.Fatalf("stderr lacks %q or repeats the password:\n%s", tt.want, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want nothing", stdout.String())
			}
		})
	}
}
