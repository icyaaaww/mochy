package main

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv/docker"
	"github.com/mochyai/mochy/internal/execenv/docker/dockertest"
	"github.com/mochyai/mochy/internal/host/domain"
)

// The sandbox is the flag's, MOCHY_SANDBOX's, or the old runner.enabled
// (RUNNER_ENABLED=true); its settings are the old runner block's and
// RUNNER_DEFAULT_IMAGE, RUNNER_WORK_DIR; a bad value is refused.
func TestSandboxConfig(t *testing.T) {
	file := writeFile(t, `runner:
  enabled: true
  label_prefix: acme
  default_image: img:1
  memory_limit: 1073741824
  nano_cpus: 2000000000
  task_timeout: 90
  network_mode: none
  work_dir: /work
`)
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want domain.SandboxProviderID
		cfg  docker.Config
		err  error
	}{
		{name: "none configured", args: []string{"--state-dir", "/s"}},
		{name: "the old runner block", args: []string{"--state-dir", "/s", "-conf", file}, want: domain.SandboxDocker,
			cfg: docker.Config{Provider: "docker", LabelPrefix: "acme", Image: "img:1", MemoryBytes: 1 << 30, NanoCPUs: 2_000_000_000,
				TaskTimeout: 90 * time.Second, NetworkMode: "none", WorkDir: "/work"}},
		{name: "the old env overrides", args: []string{"--state-dir", "/s", "-conf", file},
			env: map[string]string{"RUNNER_DEFAULT_IMAGE": "img:2", "RUNNER_WORK_DIR": "/w2"}, want: domain.SandboxDocker,
			cfg: docker.Config{Provider: "docker", LabelPrefix: "acme", Image: "img:2", MemoryBytes: 1 << 30, NanoCPUs: 2_000_000_000,
				TaskTimeout: 90 * time.Second, NetworkMode: "none", WorkDir: "/w2"}},
		{name: "RUNNER_ENABLED", args: []string{"--state-dir", "/s", "-conf", writeFile(t, "runner: {}\n")},
			env: map[string]string{"RUNNER_ENABLED": "true"}, want: domain.SandboxDocker,
			cfg: docker.Config{Provider: "docker", LabelPrefix: "devops"}},
		{name: "the flag", args: []string{"--state-dir", "/s", "--sandbox", "docker"}, want: domain.SandboxDocker,
			cfg: docker.Config{Provider: "docker"}},
		{name: "none overrides the file", args: []string{"--state-dir", "/s", "-conf", file, "--sandbox", "none"}},
		{name: "MOCHY_SANDBOX", args: []string{"--state-dir", "/s"}, env: map[string]string{"MOCHY_SANDBOX": "docker"},
			want: domain.SandboxDocker, cfg: docker.Config{Provider: "docker"}},
		{name: "unknown", args: []string{"--state-dir", "/s", "--sandbox", "vm"}, err: domain.ErrInvalidConfig},
		{name: "relative work dir", args: []string{"--state-dir", "/s", "--sandbox", "docker"},
			env: map[string]string{"RUNNER_WORK_DIR": "work"}, err: domain.ErrInvalidConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := parseConfig(tc.args, func(k string) string { return tc.env[k] }, io.Discard)
			if !errors.Is(err, tc.err) || (err == nil) != (tc.err == nil) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if err == nil && (c.Raw.Sandbox != tc.want || c.Sandbox != tc.cfg) {
				t.Fatalf("sandbox %q %+v, want %q %+v", c.Raw.Sandbox, c.Sandbox, tc.want, tc.cfg)
			}
		})
	}
}

// TestSmokeDockerSandbox: --sandbox=docker assembles the single form with
// the Docker sandbox; the old environment list answers from the daemon.
func TestSmokeDockerSandbox(t *testing.T) {
	t.Parallel()
	dockertest.New(t)
	dir := t.TempDir()
	smoke(t, "sqlite:"+filepath.Join(dir, "db"), dir, smokeRun{
		args:   []string{"--sandbox", "docker"},
		env:    []string{"RUNNER_DEFAULT_IMAGE=" + docker.Defaults.Image},
		logged: []string{"sandbox=docker"},
		step: func(t *testing.T, base, token string) {
			var envs []map[string]any
			call(t, http.MethodGet, base+"/api/v1/containers", token, "", nil, &envs)
			if len(envs) != 0 {
				t.Fatalf("a fresh owner lists %v", envs)
			}
		},
	})
}

// TestSmokeTerminalBaseURLOrigin: behind a proxy that does not keep Host,
// the terminal handshake comes from the base address's origin; the server
// lets it past the origin check (here to the unknown container's 404),
// and refuses any other origin.
func TestSmokeTerminalBaseURLOrigin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	smoke(t, "sqlite:"+filepath.Join(dir, "db"), dir, smokeRun{
		env: []string{"SERVER_BASE_URL=https://mochy.example.com/"},
		step: func(t *testing.T, base, token string) {
			for origin, want := range map[string]int{
				"https://mochy.example.com": http.StatusNotFound,
				"https://other.example.com": http.StatusForbidden,
			} {
				req, err := http.NewRequest(http.MethodGet, base+"/api/v1/containers/nope/terminal?cols=80&rows=24", nil)
				if err != nil {
					t.Fatal(err)
				}
				for k, v := range map[string]string{"Authorization": "Bearer " + token, "Origin": origin, "Connection": "Upgrade",
					"Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==",
					"Sec-WebSocket-Protocol": "terminal.v1"} {
					req.Header.Set(k, v)
				}
				resp, err := testClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != want {
					t.Errorf("handshake from %s = %d %s, want %d", origin, resp.StatusCode, b, want)
				}
			}
		},
	})
}
