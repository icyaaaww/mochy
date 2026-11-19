package main

import (
	"os"
	"path/filepath"
	"testing"
)

// userConfigBase points os.UserConfigDir at a fresh directory and returns it.
func userConfigBase(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MOCHY_HOME", "")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func TestMigrateCarriesOverTheOldClientsPairing(t *testing.T) {
	base := userConfigBase(t)
	legacy := filepath.Join(base, "eino-machine")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "config.json"), []byte(`{"server":"https://old"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := migrateLegacyConfig(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "mochy")
	if got, err := os.ReadFile(filepath.Join(dir, "config.json")); err != nil || string(got) != `{"server":"https://old"}` {
		t.Fatalf("pairing not carried over: %q, %v", got, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("old config dir still there: %v", err)
	}
}

func TestMigrateKeepsAnExistingPairing(t *testing.T) {
	base := userConfigBase(t)
	for name, server := range map[string]string{"eino-machine": "https://old", "mochy": "https://new"} {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(server), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := migrateLegacyConfig(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(base, "mochy", "config.json")); string(got) != "https://new" {
		t.Fatalf("existing mochy pairing overwritten: %q", got)
	}
}

func TestConfigDirWithoutOldClient(t *testing.T) {
	base := userConfigBase(t)
	if err := migrateLegacyConfig(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "mochy")); !os.IsNotExist(err) {
		t.Fatalf("nothing to migrate, but a config dir appeared: %v", err)
	}
	dir, err := configDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "mochy"); dir != want {
		t.Fatalf("configDir = %q, want %q", dir, want)
	}
}

func TestConfigDirHonorsMochyHome(t *testing.T) {
	base := userConfigBase(t)
	if err := os.MkdirAll(filepath.Join(base, "eino-machine"), 0o700); err != nil {
		t.Fatal(err)
	}
	custom := t.TempDir()
	t.Setenv("MOCHY_HOME", custom)

	if err := migrateLegacyConfig(); err != nil {
		t.Fatal(err)
	}
	dir, err := configDir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != custom {
		t.Fatalf("configDir = %q, want MOCHY_HOME %q", dir, custom)
	}
	if _, err := os.Stat(filepath.Join(base, "eino-machine")); err != nil {
		t.Fatalf("MOCHY_HOME set, but the old config dir was moved: %v", err)
	}
}
