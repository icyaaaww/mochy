package difftest

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/difftest/compare"
	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/newsys"
	"github.com/mochyai/difftest/norm"
	"github.com/mochyai/difftest/oldsys"
	"github.com/mochyai/difftest/scenario"
)

var (
	update = flag.Bool("update", false, "record testdata/golden from the old system")
	stable = flag.Bool("stable", false, "run each scenario twice and require equal normalized transcripts")
)

// golden is one recorded scenario.
type golden struct {
	Meta       map[string]any `json:"meta"`
	Transcript map[string]any `json:"transcript"`
}

func goldenPath(name string) string { return filepath.Join("testdata", "golden", name+".json") }

func env(t *testing.T) scenario.Env {
	dsn := os.Getenv("DIFFTEST_PG_ADMIN_DSN")
	if dsn == "" {
		dsn = oldsys.DefaultAdminDSN
	}
	dir := t.TempDir()
	if os.Getenv("DIFFTEST_KEEP") == "1" {
		dir = filepath.Join(".cache", "runs", filepath.Base(t.Name())+"-"+time.Now().Format("150405"))
		_ = os.MkdirAll(dir, 0o755)
	}
	abs, _ := filepath.Abs(dir)
	return scenario.Env{PGAdminDSN: dsn, WorkDir: abs, Log: t.Logf}
}

func oldRunner() oldsys.Runner {
	src := os.Getenv("DIFFTEST_OLD_SRC")
	if src == "" {
		src = filepath.Join("..", "..", "devops-backend-9fe5a2d-ro")
	}
	abs, _ := filepath.Abs(src)
	cache, _ := filepath.Abs(".cache")
	return oldsys.Runner{Src: abs, Cache: cache, Keep: os.Getenv("DIFFTEST_KEEP") == "1"}
}

func runOld(t *testing.T, s scenario.Scenario) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	tr, err := oldRunner().Run(ctx, s, env(t))
	if err != nil {
		t.Fatal(err)
	}
	return norm.Transcript(tr)
}

// TestOld records the old system (-update) or re-runs it and compares with
// the golden, which proves the harness is deterministic.
func TestOld(t *testing.T) { oldAgainstGolden(t, scenario.All()) }

// TestLongOld is TestOld for the long scenarios (make long).
func TestLongOld(t *testing.T) { oldAgainstGolden(t, scenario.Long()) }

func oldAgainstGolden(t *testing.T, list []scenario.Scenario) {
	if testing.Short() {
		t.Skip("runs the old system")
	}
	for _, s := range list {
		t.Run(s.Name, func(t *testing.T) {
			got := runOld(t, s)
			if *update {
				writeGolden(t, s, got)
				return
			}
			want := readGolden(t, s.Name)
			if diffs := compare.Transcripts(want.Transcript, got); len(diffs) > 0 {
				t.Fatalf("old system differs from its golden:\n%s", compare.Report(diffs))
			}
		})
	}
}

// TestStable runs each scenario twice (make stable).
func TestStable(t *testing.T) { oldTwice(t, scenario.All()) }

// TestLongStable is TestStable for the long scenarios (make long).
func TestLongStable(t *testing.T) { oldTwice(t, scenario.Long()) }

func oldTwice(t *testing.T, list []scenario.Scenario) {
	if !*stable {
		t.Skip("needs -stable")
	}
	for _, s := range list {
		t.Run(s.Name, func(t *testing.T) {
			first, second := runOld(t, s), runOld(t, s)
			if diffs := compare.Transcripts(first, second); len(diffs) > 0 {
				t.Fatalf("two runs differ:\n%s", compare.Report(diffs))
			}
		})
	}
}

// TestDiff runs the new server against each golden (make diff), in the relational
// offset mode plus the offset invariants, after pairing the tools of each
// upstream request (compare.PairTools) and setting back the registered
// intended differences (compare.Registry) and the known new-server ones
// (compare.KnownNew), which the report lists apart. judgeDiff decides each
// scenario. After a full run, a known new-server difference that applied nowhere
// fails: the new server caught up, so the entry goes.
func TestDiff(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the new server")
	}
	used, ran := newAgainstGolden(t, scenario.All())
	if ran == len(scenario.All()) && !t.Failed() {
		for _, r := range compare.KnownNew {
			if !used[r.ID] {
				t.Errorf("known new-server difference %s (%s) applied nowhere: remove it from compare.KnownNew", r.ID, r.Decision)
			}
		}
	}
}

// TestLongDiff is TestDiff for the long scenarios (make long). Whether a
// known new-server difference is still needed is for the full default run to say.
func TestLongDiff(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the new server")
	}
	_, _ = newAgainstGolden(t, scenario.Long())
}

// newAgainstGolden runs the new server on each scenario of list that the -run filter
// lets through, and says which known new-server differences applied and how many
// scenarios ran.
func newAgainstGolden(t *testing.T, list []scenario.Scenario) (map[string]bool, int) {
	used, ran := map[string]bool{}, 0
	for _, s := range list {
		t.Run(s.Name, func(t *testing.T) {
			ran++
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			tr, err := newRunner().Run(ctx, s, env(t))
			stop := unsupportedStop(t, err)
			report, consistent := "", false
			if stop == nil {
				var known []compare.Applied
				report, known, consistent = diffReport(t, s, tr)
				for _, a := range known {
					used[a.Rule.ID] = true
				}
			}
			if err := judgeDiff(s, stop, consistent); err != nil {
				t.Fatalf("%v\n%s", err, report)
			}
			if stop != nil {
				t.Logf("known difference: %s\n%v", s.KnownNewDiff, stop)
				return
			}
			t.Log(report)
		})
	}
	return used, ran
}

// judgeDiff passes a scenario that matches its golden and has no
// KnownNewStop, or one whose new-server run ended as unsupported at exactly the
// step KnownNewStop names. Anything else fails: a mismatch with no known
// stop; a run that ended elsewhere; a run that went past the known stop,
// matching (remove the entry) or not (the new server now differs in a way the entry
// does not name).
func judgeDiff(s scenario.Scenario, stop *drive.StepError, consistent bool) error {
	known := s.KnownStop()
	switch {
	case stop != nil && known < 0:
		return fmt.Errorf("the new server stopped, and no KnownNewStop names it: %v", stop)
	case stop != nil && stop.Index != known:
		return fmt.Errorf("the new server stopped at step %d, KnownNewStop names step %d (%T): %v", stop.Index, known, s.KnownNewStop, stop)
	case stop != nil:
		return nil
	case known >= 0 && consistent:
		return fmt.Errorf("the new server is now consistent: remove KnownNewStop and KnownNewDiff (%q)", s.KnownNewDiff)
	case known >= 0:
		return fmt.Errorf("the new server runs past step %d (%T) and differs: rewrite or remove KnownNewStop and KnownNewDiff (%q)", known, s.KnownNewStop, s.KnownNewDiff)
	case !consistent:
		return errors.New("the new server differs")
	}
	return nil
}

// unsupportedStop is the step a new-server run ended at as unsupported, or nil
// when it ran to the end; any other run error fails the test.
func unsupportedStop(t *testing.T, err error) *drive.StepError {
	t.Helper()
	var stop *drive.StepError
	if errors.Is(err, drive.ErrUnsupported) && errors.As(err, &stop) {
		return stop
	}
	if err != nil {
		t.Fatal(err)
	}
	return nil
}

// diffReport describes a complete new-server run against its golden, returns the
// known new-server differences it set back, and says whether the rest is
// consistent.
func diffReport(t *testing.T, s scenario.Scenario, tr scenario.Transcript) (string, []compare.Applied, bool) {
	t.Helper()
	want := readGolden(t, s.Name)
	old, got := compare.PairTools(want.Transcript, norm.Transcript(tr))
	old, got, intended := compare.ApplyIntended(compare.Registry, old, got)
	old, got, known := compare.ApplyIntended(compare.KnownNew, old, got)
	diffs := append(compare.Relational(old, got), compare.StrictOffsets(tr)...)
	diffs = append(diffs, compare.CheckPlan(s, tr)...)
	report := compare.Report(diffs)
	if len(intended) > 0 {
		report += "\n" + compare.IntendedReport(intended)
	}
	if len(known) > 0 {
		report += "\n" + compare.KnownReport(known)
	}
	return report, known, len(diffs) == 0
}

func newRunner() newsys.Runner {
	src := os.Getenv("DIFFTEST_NEW_SRC")
	if src == "" {
		src = filepath.Join("..", "mochy")
	}
	abs, _ := filepath.Abs(src)
	cache, _ := filepath.Abs(".cache")
	return newsys.Runner{Src: abs, Cache: cache, Keep: os.Getenv("DIFFTEST_KEEP") == "1"}
}

func writeGolden(t *testing.T, s scenario.Scenario, tr map[string]any) {
	t.Helper()
	meta := map[string]any{"scenario": s.Name, "assets": s.Assets, "old_sha": mustSHA(t), "known_new_diff": s.KnownNewDiff,
		"script_sha256": s.ScriptHash(), "deploy_sha256": s.DeployHash()}
	if s.OldKnownBug != "" {
		meta["old_known_bug"] = s.OldKnownBug
		meta["intended"] = s.Intended
	}
	raw, err := json.MarshalIndent(golden{Meta: meta, Transcript: tr}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goldenPath(s.Name), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readGolden(t *testing.T, name string) golden {
	t.Helper()
	raw, err := os.ReadFile(goldenPath(name))
	if err != nil {
		t.Fatalf("no golden for %s (run make record): %v", name, err)
	}
	var g golden
	d := json.NewDecoder(bytesReader(raw))
	d.UseNumber()
	if err := d.Decode(&g); err != nil {
		t.Fatal(err)
	}
	checkGoldenSource(t, g)
	return g
}

func checkGoldenSource(t *testing.T, g golden) {
	t.Helper()
	want, ok := g.Meta["old_sha"].(string)
	if !ok || want == "" {
		t.Fatalf("golden %s has no old_sha", g.Meta["scenario"])
	}
	out, err := exec.Command("git", "-C", oldRunner().Src, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read old source HEAD: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("golden %s records old %s, but DIFFTEST_OLD_SRC is %s", g.Meta["scenario"], want, got)
	}
	name, _ := g.Meta["scenario"].(string)
	s, found := scenario.ByName(name)
	if !found {
		t.Fatalf("golden %s names no scenario", name)
	}
	checkHash(t, g, "script_sha256", s.ScriptHash())
	checkHash(t, g, "deploy_sha256", s.DeployHash())
}

// checkHash fails when the golden's recorded hash is missing or differs from
// what the scenario produces now: the recording was made from a different
// script or deployment config, so it has to be re-recorded.
func checkHash(t *testing.T, g golden, key, got string) {
	t.Helper()
	want, ok := g.Meta[key].(string)
	if !ok || want == "" {
		t.Fatalf("golden %s has no %s; re-record it (make record)", g.Meta["scenario"], key)
	}
	if want != got {
		t.Fatalf("golden %s records %s %s, but the scenario now hashes %s; re-record it (make record)",
			g.Meta["scenario"], key, want, got)
	}
}

func mustSHA(t *testing.T) string {
	b, err := oldsys.Build(oldRunner().Src, oldRunner().Cache)
	if err != nil {
		t.Fatal(err)
	}
	return b.SHA
}
