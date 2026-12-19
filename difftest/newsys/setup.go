package newsys

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/scenario"
)

// writeDeploy writes the eino block oldsys writes into its config file
// (scenario.EinoConfig) as the new server's deployment config in dir, so both
// systems start from the same catalog and channel with the same ids. It
// returns the file's path for --deploy-config. The web and skills blocks
// are oldsys's too.
func writeDeploy(o drive.ServerOpts) (string, error) {
	dir, upstream := o.Dir, o.Upstream
	cfg := map[string]any{
		"eino":   scenario.EinoConfig(upstream, "x", nil),
		"titles": map[string]any{"enabled": false},
	}
	if o.Step.Web {
		cfg["web"] = scenario.WebBackend(upstream)
	}
	if o.Step.Machines {
		// As oldsys: computers pair and connect with auth off, as the one
		// local user, on a loopback server.
		cfg["server"] = map[string]any{"base_url": "http://127.0.0.1"}
		cfg["machines"] = map[string]any{"enabled": true, "allow_unauthenticated_loopback": true}
	}
	if o.SkillsDir != "" {
		cfg["skills"] = map[string]any{"dirs": []any{o.SkillsDir}}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "deploy.json")
	return path, os.WriteFile(path, raw, 0o600)
}
