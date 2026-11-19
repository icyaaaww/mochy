package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Over SSH the browser and clipboard would be on the remote computer.
func TestBrowserAndClipboard_SkippedOverSSH(t *testing.T) {
	t.Setenv("BROWSER", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22")
	if err := defaultOpenBrowser("https://example.com"); err == nil {
		t.Fatal("opened a browser over SSH")
	}
	if err := defaultCopyToClipboard("ABCD-EFGH"); err == nil {
		t.Fatal("copied to a clipboard over SSH")
	}
}

// $BROWSER is the user's explicit choice and is honored even over SSH.
func TestBrowser_EnvOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the browser")
	}
	dir := t.TempDir()
	got := filepath.Join(dir, "url")
	browser := filepath.Join(dir, "browser")
	if err := os.WriteFile(browser, []byte("#!/bin/sh\nprintf %s \"$1\" > "+got+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", browser)
	t.Setenv("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22")
	const url = "https://devops.example.com/chat/settings/devices?pair=abc&x=1"
	if err := defaultOpenBrowser(url); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, _ := os.ReadFile(got); string(data) == url {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _ := os.ReadFile(got)
	t.Fatalf("browser got %q, want %q", data, url)
}

func TestBrowser_NoDisplayOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("display detection is for Linux")
	}
	for _, k := range []string{"BROWSER", "SSH_CONNECTION", "SSH_TTY", "DISPLAY", "WAYLAND_DISPLAY"} {
		t.Setenv(k, "")
	}
	if err := defaultOpenBrowser("https://example.com"); err == nil {
		t.Fatal("opened a browser without a display")
	}
}
