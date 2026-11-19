//go:build darwin || linux

package hostexec_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// fakeRg puts an rg on a fresh PATH directory that records its working
// directory and arguments, prints out to stdout and errOut to stderr and
// exits with code.
func fakeRg(t *testing.T, out, errOut string, code int) (dir, log string) {
	t.Helper()
	dir = t.TempDir()
	log = filepath.Join(dir, "log")
	script := "#!/bin/sh\npwd > '" + log + "'\nprintf '%s\\n' \"$@\" >> '" + log + "'\n" +
		"printf '%s' '" + out + "'\nprintf '%s' '" + errOut + "' >&2\nexit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, log
}

// With rg on PATH it runs from the world root, given no path for the root
// itself, with no shell between; its exits are read as rg means them, so a
// failure is never taken for "no matches".
func TestGrepRunsRg(t *testing.T) {
	for _, tc := range []struct {
		name       string
		out, err   string
		code       int
		wantOut    string
		wantRefuse string
	}{
		{"matches", "a.go\n", "", 0, "a.go\n", ""},
		{"no match", "", "", 1, "", ""},
		{"no match with a warning", "", "rg: ./.gitignore: line 1: error parsing glob", 1, "", ""},
		{"some files unreadable", "a.go\n", "rg: b: Permission denied", 2, "a.go\n", ""},
		{"bad pattern", "", "rg: regex parse error", 2, "", "rg: regex parse error"},
		{"unexpected exit", "", "", 3, "", "rg exited with"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, log := fakeRg(t, tc.out, tc.err, tc.code)
			h := hostWithPath(t, dir)
			w, root := h.world()
			req := hostexec.GrepReq{World: w, Path: ".", Pattern: "-x", Mode: "files_with_matches", Globs: []string{"!.git"}}
			b, _ := json.Marshal(req)
			id := callID()
			h.x.Call(proto.Call{ID: id, Kind: hostexec.OpFSGrep, Payload: b, Epoch: 1, TimeoutMS: (20 * time.Second).Milliseconds()})
			end, r := h.result(id)
			if end.Outcome != proto.OutcomeCompleted {
				t.Fatalf("end %+v", end)
			}
			if tc.wantRefuse != "" {
				if r.Err == nil || r.Err.Code != hostexec.CodeSearch || !strings.Contains(r.Err.Msg, tc.wantRefuse) {
					t.Fatalf("reply %+v, want a %q refusal", r, tc.wantRefuse)
				}
				return
			}
			var res hostexec.GrepRes
			if r.Err != nil || json.Unmarshal(r.Result, &res) != nil || string(res.Output) != tc.wantOut {
				t.Fatalf("reply %+v (output %q), want %q", r, res.Output, tc.wantOut)
			}
			got, _ := os.ReadFile(log)
			lines := strings.Split(strings.TrimSpace(string(got)), "\n")
			if real, _ := filepath.EvalSymlinks(lines[0]); real != root {
				t.Errorf("rg ran in %s, want the world root %s", lines[0], root)
			}
			if args := strings.Join(lines[1:], " "); !strings.HasSuffix(args, "-l -e -x") || !strings.Contains(args, "--glob !.git") {
				t.Errorf("rg args = %s", args)
			}
		})
	}
}
