package s3server

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const requireDockerChildEnv = "S3SERVER_REQUIRE_DOCKER_CHILD"

// TestRequireDocker: without docker the S3 cases skip, and fail instead
// when MOCHY_REQUIRE_S3=1. Skip and failure end the test, so each case runs
// in a child process whose PATH finds no docker.
func TestRequireDocker(t *testing.T) {
	if os.Getenv(requireDockerChildEnv) == "1" {
		RequireDocker(t)
		t.Log("RequireDocker returned")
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
		{"required fails", "1", false, "docker is not available and MOCHY_REQUIRE_S3=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestRequireDocker$", "-test.v")
			cmd.Env = []string{"PATH=" + t.TempDir(), requireDockerChildEnv + "=1"}
			if tc.require != "" {
				cmd.Env = append(cmd.Env, RequireS3Env+"="+tc.require)
			}
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatalf("child err = %v, want ok=%v\n%s", err, tc.ok, out)
			}
			if !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "RequireDocker returned") {
				t.Fatalf("child output lacks %q or went on without docker\n%s", tc.want, out)
			}
		})
	}
}

// TestStart: a started server serves its bucket at the URL it names.
func TestStart(t *testing.T) {
	s := Start(t)
	s.Bucket(t, "start")
	if u := s.URL("start", "p/"); !strings.HasPrefix(u, "s3://start?") || !strings.Contains(u, "prefix=p%2F") {
		t.Fatalf("URL = %q", u)
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") != AccessKey {
		t.Fatal("Start did not set the credentials")
	}
}
