package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The memories block keeps upstream's defaults for what it leaves out,
// applies the bounds, and still accepts the old state_dir; without a file
// memory is off.
func TestMemoryConfig(t *testing.T) {
	if cfg, err := loadMemory(""); err != nil || cfg.Enabled || !cfg.GenerateMemories || cfg.MaxRolloutsPerStartup != 2 {
		t.Fatalf("no file: %+v %v", cfg, err)
	}
	path := filepath.Join(t.TempDir(), "deploy.yaml")
	body := "memories:\n  enabled: true\n  state_dir: /data/memory-state\n  generate_memories: false\n  max_rollouts_per_startup: 500\n  extract_model: small\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadMemory(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.GenerateMemories || !cfg.UseMemories || cfg.MaxRolloutsPerStartup != 128 || cfg.ExtractModel != "small" || cfg.MaxUnusedDays != 30 {
		t.Fatalf("config %+v", cfg)
	}
	if err := os.WriteFile(path, []byte("memories: [1]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMemory(path); err == nil {
		t.Fatal("a malformed block loaded")
	}
}
