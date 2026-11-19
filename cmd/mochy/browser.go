package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Swapped by tests.
var (
	openBrowser     = defaultOpenBrowser
	copyToClipboard = defaultCopyToClipboard
)

// remoteSession reports an SSH login: a browser or clipboard here would be
// on the remote computer, not in front of the user.
func remoteSession() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

// defaultOpenBrowser starts the user's browser on url. $BROWSER wins, as an
// explicit choice; otherwise nothing is opened over SSH or without a display.
func defaultOpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch {
	case os.Getenv("BROWSER") != "":
		cmd = exec.Command(os.Getenv("BROWSER"), url)
	case remoteSession():
		return errors.New("remote session")
	case runtime.GOOS == "darwin":
		cmd = exec.Command("open", url)
	case runtime.GOOS == "windows":
		// Not "cmd /c start": cmd would interpret & and other characters in url.
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "":
		cmd = exec.Command("xdg-open", url)
	default:
		return errors.New("no display")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // the launcher exits quickly; do not leave a zombie
	return nil
}

// defaultCopyToClipboard puts s on the system clipboard, trying the usual
// tools in turn. The caller treats failure as "not copied".
func defaultCopyToClipboard(s string) error {
	if remoteSession() {
		return errors.New("remote session")
	}
	var tools [][]string
	switch runtime.GOOS {
	case "darwin":
		tools = [][]string{{"pbcopy"}}
	case "windows":
		tools = [][]string{{"clip"}}
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			tools = append(tools, []string{"wl-copy"})
		}
		if os.Getenv("DISPLAY") != "" {
			tools = append(tools, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	err := errors.New("no clipboard tool")
	for _, tool := range tools {
		if _, lookErr := exec.LookPath(tool[0]); lookErr != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		cmd := exec.CommandContext(ctx, tool[0], tool[1:]...)
		cmd.Stdin = strings.NewReader(s)
		err = cmd.Run()
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}
