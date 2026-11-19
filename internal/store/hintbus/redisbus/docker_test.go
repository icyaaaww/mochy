package redisbus

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mochyai/mochy/internal/store/storetest/bustest"
)

// RequireRedisEnv, set to 1, turns a missing docker into a failure: a run
// that must prove the bus against a real Redis (CI) cannot report the
// skipped case as passing. The counterpart of matrix.RequirePGEnv.
const RequireRedisEnv = "MOCHY_REQUIRE_REDIS"

// redisImage is the newest Redis release at least two weeks old when it
// was pinned.
const redisImage = "redis:8.10.2-alpine"

// requireDocker skips t when docker cannot run a container, or fails it
// when RequireRedisEnv is 1.
func requireDocker(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").CombinedOutput()
	if err == nil {
		return
	}
	if os.Getenv(RequireRedisEnv) == "1" {
		t.Fatalf("docker is not available and %s=1: %v %s", RequireRedisEnv, err, out)
	}
	t.Skipf("docker is not available, so there is no real Redis to disconnect: %v", err)
}

// redisLoop is the container's command: redis-server under a shell that
// starts it again whenever it dies. Without persistence it comes back
// empty.
const redisLoop = `while :; do redis-server --save "" --appendonly no; done`

// realRedis starts a Redis container on a loopback port docker picks (one
// picked here and freed first can be taken by a parallel test before
// docker binds it) and removes it when t ends. restart kills the server
// inside the container, which ends its connections as a crash would; the
// container keeps its port, which docker restart may move.
func realRedis(t *testing.T) (addr string, restart func(t *testing.T)) {
	requireDocker(t)
	name := "mochy-redisbus-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	docker(t, 3*time.Minute, "run", "-d", "--name", name, "-p", "127.0.0.1::6379", redisImage, "sh", "-c", redisLoop)
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "rm", "-f", name).CombinedOutput(); err != nil {
			t.Errorf("docker rm %s: %v %s", name, err, out)
		}
	})
	addr = hostPort(t, name, "6379/tcp")
	waitPing(t, addr)
	return addr, func(t *testing.T) {
		docker(t, time.Minute, "exec", name, "sh", "-c", "kill -9 $(pidof redis-server)")
		waitPing(t, addr)
	}
}

func docker(t *testing.T, limit time.Duration, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("docker %v: %v %s", args, err, out)
	}
}

// hostPort is the loopback address docker published container port p of
// container name on.
func hostPort(t *testing.T, name, p string) string {
	t.Helper()
	out, err := exec.Command("docker", "port", name, p).Output()
	if err != nil {
		t.Fatalf("docker port %s %s: %v", name, p, err)
	}
	addr, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if addr == "" {
		t.Fatalf("docker port %s %s: no binding", name, p)
	}
	return addr
}

func waitPing(t *testing.T, addr string) {
	t.Helper()
	c := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer func() { _ = c.Close() }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := c.Ping(ctx).Err()
		cancel()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("redis at %s not ready: %v", addr, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestRealRedisContract: the bus keeps the contract on a real Redis,
// whose Break is a killed and restarted server.
func TestRealRedisContract(t *testing.T) {
	addr, restart := realRedis(t)
	bustest.Run(t, env(addr, restart))
}

const requireDockerChildEnv = "REDISBUS_REQUIRE_DOCKER_CHILD"

// TestRequireDocker: without docker the case skips, and fails instead
// when MOCHY_REQUIRE_REDIS=1. Skip and failure end the test, so each case
// runs in a child process whose PATH finds no docker.
func TestRequireDocker(t *testing.T) {
	if os.Getenv(requireDockerChildEnv) == "1" {
		requireDocker(t)
		t.Log("requireDocker returned")
		return
	}
	for _, tc := range []struct {
		name    string
		require string
		ok      bool
		want    string
	}{
		{"unset skips", "", true, "--- SKIP: TestRequireDocker"},
		{"not 1 skips", "0", true, "--- SKIP: TestRequireDocker"},
		{"required fails", "1", false, "docker is not available and MOCHY_REQUIRE_REDIS=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestRequireDocker$", "-test.v")
			cmd.Env = []string{"PATH=" + t.TempDir(), requireDockerChildEnv + "=1"}
			if tc.require != "" {
				cmd.Env = append(cmd.Env, RequireRedisEnv+"="+tc.require)
			}
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatalf("child err = %v, want ok=%v\n%s", err, tc.ok, out)
			}
			if !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "requireDocker returned") {
				t.Fatalf("child output lacks %q or went on without docker\n%s", tc.want, out)
			}
		})
	}
}
