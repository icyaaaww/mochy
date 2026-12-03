//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// backoffAnchor is the head of model/domain.Backoff, the retry wait.
const backoffAnchor = "func (p RetryPolicy) Delay(n int) time.Duration {\n"

var instant struct {
	once sync.Once
	path string
	err  error
}

// instantServer is the server binary with the retry wait of a model call
// built out: Backoff returns 0, so a channel spends its eleven requests
// in a moment instead of in the two and a half minutes of the real curve.
// Everything else (the cap, the order of the channels, the stream a client
// sees) is the real code; the wait is the one thing the tests of those
// rules do not look at. It is built once per test process, on first use.
func instantServer() (string, error) {
	instant.once.Do(func() { instant.path, instant.err = buildInstantServer() })
	return instant.path, instant.err
}

func buildInstantServer() (string, error) {
	root, err := filepath.Abs("../..")
	if err != nil {
		return "", err
	}
	real := filepath.Join(root, "internal", "model", "domain", "retry.go")
	src, err := os.ReadFile(real)
	if err != nil {
		return "", err
	}
	if strings.Count(string(src), backoffAnchor) != 1 {
		return "", fmt.Errorf("%s no longer has exactly one %q: update the instant-backoff build", real, strings.TrimSpace(backoffAnchor))
	}
	patched := filepath.Join(bins.dir, "retry_instant.go")
	body := strings.Replace(string(src), backoffAnchor, backoffAnchor+"\treturn 0\n", 1)
	if err := os.WriteFile(patched, []byte(body), 0o600); err != nil {
		return "", err
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {real: patched}})
	if err != nil {
		return "", err
	}
	overlayFile := filepath.Join(bins.dir, "overlay.json")
	if err := os.WriteFile(overlayFile, overlay, 0o600); err != nil {
		return "", err
	}
	out := filepath.Join(bins.dir, "server-instant")
	return out, build(out, []string{"-overlay", overlayFile}, "./cmd/server")
}
