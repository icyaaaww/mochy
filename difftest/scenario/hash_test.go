package scenario

import (
	"testing"
	"time"
)

// TestHashesBindTheScriptAndTheConfig checks that the two hashes a golden
// records move exactly when the thing they name moves: the script hash when
// a step or an upstream reply changes, the deploy hash when a server's
// deployment config changes, and neither when the scenario is only renamed
// or its asset list edited.
func TestHashesBindTheScriptAndTheConfig(t *testing.T) {
	base := Every()[0]
	script, deploy := base.ScriptHash(), base.DeployHash()

	renamed := base
	renamed.Name = base.Name + "-copy"
	renamed.Assets = append([]string{}, base.Assets...)
	renamed.Assets = append(renamed.Assets, "extra")
	if renamed.ScriptHash() != script || renamed.DeployHash() != deploy {
		t.Fatal("name and assets are not part of either hash")
	}

	changed := base
	changed.Steps = append([]Step{}, base.Steps...)
	changed.Steps = append(changed.Steps, Sleep{For: time.Second})
	if changed.ScriptHash() == script {
		t.Fatal("a changed step did not move the script hash")
	}
	if changed.DeployHash() != deploy {
		t.Fatal("a step that starts no server moved the deploy hash")
	}

	replied := base
	replied.Upstream = nil
	if replied.ScriptHash() == script {
		t.Fatal("changed upstream replies did not move the script hash")
	}

	configured := base
	configured.Steps = make([]Step, len(base.Steps))
	copy(configured.Steps, base.Steps)
	configured.Steps[0] = StartServer{Proc: "A", Machines: true, Web: true, ShutdownBudget: 20 * time.Second}
	if configured.DeployHash() == deploy {
		t.Fatal("a changed deployment config did not move the deploy hash")
	}
	if configured.ScriptHash() == script {
		t.Fatal("a changed start step did not move the script hash")
	}
}

// TestEveryScenarioHashes checks every scenario produces both hashes and
// that two scenarios with different steps do not share a script hash.
func TestEveryScenarioHashes(t *testing.T) {
	seen := map[string]string{}
	for _, s := range Every() {
		if s.ScriptHash() == "" || s.DeployHash() == "" {
			t.Errorf("%s: empty hash", s.Name)
		}
		if other, ok := seen[s.ScriptHash()]; ok {
			t.Errorf("%s and %s share a script hash", s.Name, other)
		}
		seen[s.ScriptHash()] = s.Name
	}
}
