//go:build darwin || linux

package hostexec

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Ports of 910e189 cmd/mochy/shell_test.go.

func fakeShell(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPickShell(t *testing.T) {
	dir := t.TempDir()
	fish := fakeShell(t, dir, "fish")
	zsh := fakeShell(t, dir, "zsh")
	t.Setenv("PATH", dir)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	works := func(string) error { return nil }
	var probed []string
	only := func(ok string) func(string) error {
		return func(sh string) error {
			probed = append(probed, sh)
			if sh == ok {
				return nil
			}
			return errors.New("broken profile")
		}
	}

	cases := []struct {
		name       string
		candidates []string
		probe      func(string) error
		want       string
	}{
		{"default shell first, even fish", []string{fish, zsh}, works, fish},
		{"names resolve on PATH", []string{"zsh"}, works, zsh},
		{"an unusable shell falls through", []string{fish, zsh}, only(zsh), zsh},
		{"a missing shell falls through", []string{"/no/such/shell", "fish"}, works, fish},
		{"empty candidates are skipped", []string{"", zsh}, works, zsh},
		{"nothing usable means /bin/sh", []string{fish, "nope"}, only("x"), "/bin/sh"},
		{"no candidates means /bin/sh", nil, works, "/bin/sh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickShell(tc.candidates, tc.probe, logger); got != tc.want {
				t.Fatalf("pickShell = %q, want %q", got, tc.want)
			}
		})
	}

	probed = nil
	pickShell([]string{fish, fish, "fish", zsh}, only(zsh), logger)
	if len(probed) != 3 || probed[0] != fish || probed[1] != fish || probed[2] != zsh {
		// "fish" by name is a distinct candidate that resolves to the same file.
		t.Fatalf("probed = %v", probed)
	}
}

func TestProbeShell(t *testing.T) {
	if err := probeShell("/bin/sh"); err != nil {
		t.Fatalf("probe /bin/sh: %v", err)
	}
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := probeShell(broken); err == nil {
		t.Fatal("a shell that cannot run true passed the probe")
	}
}

func TestShellCandidatesStartWithSHELL(t *testing.T) {
	t.Setenv("SHELL", "/opt/custom/fish")
	c := shellCandidates()
	if want := []string{"/opt/custom/fish", "bash", "sh"}; !slices.Equal(c, want) {
		t.Fatalf("candidates = %v", c)
	}
}

func TestArgvNeedsExactlyOneForm(t *testing.T) {
	e := &Executor{shell: "/bin/zsh"}
	for _, tc := range []struct {
		argv          []string
		script, shell string
		want          []string
	}{
		{[]string{"echo", "x"}, "", "", []string{"echo", "x"}},
		{nil, "echo x", "", []string{"/bin/zsh", "-l", "-c", "echo x"}},
		{nil, "echo x", "bash", []string{"bash", "-l", "-c", "echo x"}},
		{nil, "echo x", "/usr/local/bin/pwsh", []string{"/usr/local/bin/pwsh", "-Command", powerShellUTF8 + "echo x"}},
		{nil, "echo x", "PowerShell.exe", []string{"PowerShell.exe", "-Command", powerShellUTF8 + "echo x"}},
		{nil, "", "", nil},
		{[]string{"echo"}, "echo", "", nil},
		{[]string{"echo"}, "", "bash", nil},
	} {
		got, err := e.argv(tc.argv, tc.script, tc.shell)
		if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
			t.Errorf("argv(%q, %q, %q) = %q, %v; want %q", tc.argv, tc.script, tc.shell, got, err, tc.want)
		}
	}
}

func TestLookPathRelativeToCommandDir(t *testing.T) {
	work := t.TempDir()
	bin := filepath.Join(work, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	want := fakeShell(t, bin, "reltool")
	env := []string{"PATH=bin:/usr/bin"}
	got, err := lookPath("reltool", env, work)
	if err != nil || got != want {
		t.Fatalf("lookPath in work = %q, %v; want %q", got, err, want)
	}
	if _, err := lookPath("reltool", env, t.TempDir()); err == nil {
		t.Fatal("lookPath resolved relative PATH outside the command's dir")
	}
}
