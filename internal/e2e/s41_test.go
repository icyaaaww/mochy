//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv/docker/dockertest"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// s41Prefix labels the containers this test makes, so they are removed
// whatever happens.
const s41Prefix = "mochye2e"

// The single form with the Docker sandbox: a branch with no focus
// runs its first exec_command in a container made for it, and the result
// notes that the environment was auto-created; the second command runs in
// the same container without the note, and the old environment list shows
// it.
func TestS41DockerSandboxAutoCreates(t *testing.T) {
	dockertest.New(t)
	t.Cleanup(func() {
		out, err := exec.Command("docker", "ps", "-aq", "--filter", "label="+s41Prefix+".user_id").Output()
		if ids := strings.Fields(string(out)); err == nil && len(ids) > 0 {
			if err := exec.Command("docker", append([]string{"rm", "-f"}, ids...)...).Run(); err != nil {
				t.Logf("remove the test's containers: %v", err)
			}
		}
	})
	dir := t.TempDir()
	conf := filepath.Join(dir, "deploy.yaml")
	if err := os.WriteFile(conf, []byte("runner:\n  enabled: true\n  label_prefix: "+s41Prefix+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	up := fakeoai.New(t,
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_1", Name: "exec_command", Arguments: `{"cmd":"uname -s; echo $((6*7))"}`}}},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_2", Name: "exec_command", Arguments: `{"cmd":"hostname"}`}}},
		fakeoai.Text("done"))
	s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(dir, "state"), "--deploy-config", conf)
	preset := s.configure(up, "shell")
	adm := s.newTree(preset, "run it")
	if es := s.follow(adm.Exec, "").toEnd(t); text(es) != "done" {
		t.Fatalf("run = %q after %s", text(es), types(es))
	}
	reqs := up.Requests()
	if len(reqs) != 3 {
		t.Fatalf("upstream calls = %d, want 3", len(reqs))
	}
	first, second := string(reqs[1].Body), string(reqs[2].Body)
	if !strings.Contains(first, `Environment auto-created: `) || !strings.Contains(first, `Output:\nLinux\n42`) {
		t.Fatalf("the first result lacks the note or the output: %s", first)
	}
	if strings.Count(second, "Environment auto-created: ") != 1 {
		t.Fatalf("the second result notes the environment again: %s", second)
	}
	var envs []struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		State string `json:"state"`
		Image string `json:"image"`
	}
	s.call(http.MethodGet, "/api/v1/containers", nil, http.StatusOK, &envs)
	if len(envs) != 1 || envs[0].Kind != "container" || envs[0].State != "running" || !strings.Contains(first, envs[0].ID) {
		t.Fatalf("environments = %+v, want the one the note names", envs)
	}
	if !strings.Contains(second, envs[0].ID[:12]) {
		t.Fatalf("the second command ran elsewhere than %s: %s", envs[0].ID, second)
	}
}
