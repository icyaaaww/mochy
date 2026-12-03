//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const probeEnv = "MOCHY_E2E_PROBE"

func runProbe(mode string, m *testing.M) int {
	switch mode {
	case "child-race":
		fmt.Fprint(os.Stderr, "==================\nWARNING: DATA RACE\nWrite at 0x00c000100000 by goroutine 7:\n==================\nprobe ready\n")
		time.Sleep(time.Minute)
		return 0
	case "child-clean":
		fmt.Fprintln(os.Stderr, "probe: clean exit")
		return 0
	default:
		if strings.HasPrefix(mode, "run-") {
			return m.Run()
		}
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", probeEnv, mode)
		return 2
	}
}

func TestProcCleanupInspectsChildLogs(t *testing.T) {
	t.Parallel()
	if mode := os.Getenv(probeEnv); strings.HasPrefix(mode, "run-") {
		kind := strings.TrimPrefix(mode, "run-")
		p := spawn(t, "probe", os.Args[0])
		p.cmd.Env = withProbeEnv("child-" + kind)
		p.begin()
		go func() { _, _ = io.Copy(io.Discard, p.stdout) }()
		if kind == "race" {
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(p.logs(), "probe ready") {
				if time.Now().After(deadline) {
					t.Fatalf("probe did not emit ready marker:\n%s", p.logs())
				}
				time.Sleep(5 * time.Millisecond)
			}
			return
		}
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
			t.Fatalf("probe %s did not exit", kind)
		}
		return
	}

	cases := []struct {
		kind    string
		wantErr bool
		wantOut string
	}{
		{kind: "race", wantErr: true, wantOut: "probe: data race in child process:"},
		{kind: "clean", wantErr: false, wantOut: "PASS"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcCleanupInspectsChildLogs$", "-test.v")
			cmd.Env = withProbeEnv("run-" + tc.kind)
			out, err := cmd.CombinedOutput()
			if tc.wantErr {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("sub-test error = %v, want non-zero exit:\n%s", err, out)
				}
			} else {
				if err != nil {
					t.Fatalf("sub-test failed: %v\n%s", err, out)
				}
				if strings.Contains(string(out), "probe stderr:") {
					t.Fatalf("clean passing test logged child stderr:\n%s", out)
				}
			}
			if !strings.Contains(string(out), tc.wantOut) {
				t.Fatalf("sub-test output missing %q:\n%s", tc.wantOut, out)
			}
		})
	}
}

func withProbeEnv(val string) []string {
	prefix := probeEnv + "="
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, prefix) {
			env = append(env, kv)
		}
	}
	return append(env, prefix+val)
}
