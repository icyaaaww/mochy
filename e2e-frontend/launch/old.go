package launch

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// oldServerOverlay replaces internal/server/server.go of the old backend:
// Start listens on $E2E_LISTEN when set. It is the only build-time change
// (difftest/oldsys builds the same way).
//
//go:embed oldserver.go.txt
var oldServerOverlay []byte

// oldEncryptionKey is a fixed PROVIDER_ENCRYPTION_KEY (64 hex).
const oldEncryptionKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// ErrDirtyOldSource: the old checkout has changes, so a binary would not
// match its commit.
var ErrDirtyOldSource = errors.New("launch: old backend checkout has uncommitted changes")

// OldBinary is the built old server.
type OldBinary struct {
	SHA string
	Bin string
}

// BuildOld compiles cmd/server of the old backend at src into
// cacheDir/old/<sha>/server unless it is there. The source is never
// written; health reports the commit as its version.
func BuildOld(ctx context.Context, src, cacheDir string) (OldBinary, error) {
	sha, err := gitOut(src, "rev-parse", "HEAD")
	if err != nil {
		return OldBinary{}, err
	}
	dirty, err := gitOut(src, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return OldBinary{}, err
	}
	if dirty != "" {
		return OldBinary{}, fmt.Errorf("%w: %s", ErrDirtyOldSource, src)
	}
	dir := filepath.Join(cacheDir, "old", sha)
	b := OldBinary{SHA: sha, Bin: filepath.Join(dir, "server")}
	if _, err := os.Stat(b.Bin); err == nil {
		return b, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return OldBinary{}, err
	}
	overlay, err := writeOldOverlay(src, dir)
	if err != nil {
		return OldBinary{}, err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-overlay", overlay,
		"-ldflags", "-X devops-backend/internal/api.CommitHash="+sha, "-o", b.Bin+".tmp", "./cmd/server")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
	if out, err := cmd.CombinedOutput(); err != nil {
		return OldBinary{}, fmt.Errorf("launch: build old server: %w\n%s", err, out)
	}
	return b, os.Rename(b.Bin+".tmp", b.Bin)
}

func writeOldOverlay(src, dir string) (string, error) {
	replacement := filepath.Join(dir, "server.go")
	if err := os.WriteFile(replacement, oldServerOverlay, 0o644); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(filepath.Join(src, "internal", "server", "server.go"))
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(map[string]map[string]string{"Replace": {abs: replacement}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "overlay.json")
	return path, os.WriteFile(path, raw, 0o644)
}

// StartOld writes the old server's config.yaml in dir (the same eino block
// the new server gets, on the given database, auth off) and starts it on a free
// loopback port with env added; it serves only /api.
func StartOld(ctx context.Context, bin, dir, upstream, dsn string, env ...string) (*Server, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	addr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"database": map[string]any{"dsn": dsn},
		"server":   map[string]any{"base_url": "http://" + addr, "log_level": "debug"},
		"auth":     map[string]any{"enabled": false, "frontend_url": machineSiteURL},
		"eino":     einoBlock(upstream),
		"runner":   map[string]any{"enabled": false},
		"storage":  map[string]any{"blob_url": ""},
		"memories": map[string]any{"enabled": false, "generate_memories": false, "use_memories": false},
		// The devices page is part of the frontend, so user machines are on
		// with the loopback dev identity the rest of the harness uses.
		"machines": map[string]any{"enabled": true, "allow_unauthenticated_loopback": true},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	conf := filepath.Join(dir, "config.yaml") // JSON is YAML
	if err := os.WriteFile(conf, raw, 0o600); err != nil {
		return nil, err
	}
	o := Options{Bin: bin, Dir: dir, Addr: addr, DSN: dsn,
		Env: append([]string{"PROVIDER_ENCRYPTION_KEY=" + oldEncryptionKey, "E2E_LISTEN=" + addr}, env...)}
	return spawn(ctx, o, []string{"-conf", conf})
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("launch: git %v in %s: %w", args, dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}
