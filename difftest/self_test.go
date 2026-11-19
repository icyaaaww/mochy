package difftest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mochyai/difftest/compare"
	"github.com/mochyai/difftest/drive"
	"github.com/mochyai/difftest/oldsys"
	"github.com/mochyai/difftest/scenario"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// The harness talks to both systems only through processes, HTTP and SSE.
func TestIsolation(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-test", "./...")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "devops-backend") || strings.HasPrefix(dep, "github.com/mochyai/mochy") {
			t.Errorf("difftest depends on %s", dep)
		}
	}
}

func TestSharedServerIsRefused(t *testing.T) {
	tests := []struct {
		dsn  string
		want error
	}{
		{"postgres://u:p@127.0.0.1:55449/x?sslmode=disable", oldsys.ErrSharedServer},
		{"postgres://u:p@localhost:55449/x", oldsys.ErrSharedServer},
		{oldsys.DefaultAdminDSN, nil},
	}
	for _, tt := range tests {
		if err := oldsys.CheckAdminDSN(tt.dsn); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.dsn, err, tt.want)
		}
	}
	_, err := oldsys.Runner{}.Run(context.Background(), scenario.Scenario{Name: "guard"},
		scenario.Env{PGAdminDSN: "postgres://u:p@127.0.0.1:55449/x"})
	if !errors.Is(err, oldsys.ErrSharedServer) {
		t.Fatalf("run on 55449: %v", err)
	}
}

// A hand-edited golden frame is reported as exactly one difference.
func TestEditedGoldenFrameIsReported(t *testing.T) {
	for _, s := range scenario.Every() {
		g := readGolden(t, s.Name)
		streams, _ := g.Transcript["streams"].(map[string]any)
		var name string
		for k, v := range streams {
			if l, _ := v.([]any); len(l) > 1 && (name == "" || k < name) {
				name = k
			}
		}
		if name == "" {
			t.Fatalf("%s: golden has no stream to edit", s.Name)
		}
		edited := readGolden(t, s.Name).Transcript
		frame := edited["streams"].(map[string]any)[name].([]any)[1].(map[string]any)
		frame["event"].(map[string]any)["type"] = "EDITED"
		diffs := compare.Transcripts(g.Transcript, edited)
		if len(diffs) != 1 || diffs[0].Channel != "streams/"+name || diffs[0].Index != 1 || diffs[0].Path != "event.type" {
			t.Errorf("%s: %v", s.Name, diffs)
		}
		if diffs := compare.Transcripts(g.Transcript, readGolden(t, s.Name).Transcript); len(diffs) != 0 {
			t.Errorf("%s: golden differs from itself: %v", s.Name, diffs)
		}
	}
}

func TestEveryScenarioIsDocumented(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range scenario.Every() {
		if seen[s.Name] || len(s.Assets) == 0 || len(s.Steps) == 0 {
			t.Errorf("scenario %+v", s.Name)
		}
		if s.OldKnownBug != "" && s.Intended == "" {
			t.Errorf("%s: a known old bug needs the intended behaviour beside it", s.Name)
		}
		if (s.KnownNewDiff != "") != (s.KnownStop() >= 0) {
			t.Errorf("%s: KnownNewDiff and a KnownNewStop naming one of its steps go together", s.Name)
		}
		seen[s.Name] = true
	}
}

// The old goldens keep raw offsets, so they must satisfy the id invariants
// the new server is held to.
func TestGoldensKeepTheOffsetInvariants(t *testing.T) {
	for _, s := range scenario.Every() {
		raw, err := json.Marshal(readGolden(t, s.Name).Transcript)
		if err != nil {
			t.Fatal(err)
		}
		var tr scenario.Transcript
		if err := json.Unmarshal(raw, &tr); err != nil {
			t.Fatal(err)
		}
		if diffs := compare.Offsets(tr); len(diffs) > 0 {
			t.Errorf("%s:\n%s", s.Name, compare.Report(diffs))
		}
	}
}

// A recording is held to the plan of its scenario, as the new-server run is: the
// old system made the planned model calls, kept the branches apart and
// answered every tool call once. The golden holds placeholders for ids and
// the tokens as they were, which is all the plan reads.
func TestGoldensKeepTheirPlan(t *testing.T) {
	planned := 0
	for _, s := range scenario.Every() {
		if s.Plan == nil {
			continue
		}
		planned++
		raw, err := json.Marshal(readGolden(t, s.Name).Transcript)
		if err != nil {
			t.Fatal(err)
		}
		var tr scenario.Transcript
		if err := json.Unmarshal(raw, &tr); err != nil {
			t.Fatal(err)
		}
		if diffs := compare.CheckPlan(s, tr); len(diffs) > 0 {
			t.Errorf("%s:\n%s", s.Name, compare.Report(diffs))
		}
	}
	if planned == 0 {
		t.Error("no scenario has a plan")
	}
}

// judgeDiff excuses only a new-server run that ends as unsupported at the step
// KnownNewStop names; every other outcome of a known difference fails, and
// so does any mismatch without one.
func TestJudgeDiff(t *testing.T) {
	steps := []scenario.Step{scenario.StartServer{Proc: "A"}, scenario.StartComputer{Proc: "A"}, scenario.Sleep{}}
	plain := scenario.Scenario{Name: "plain", Steps: steps}
	known := scenario.Scenario{Name: "known", Steps: steps, KnownNewStop: scenario.StartComputer{}, KnownNewDiff: "no computer"}
	stopAt := func(i int) *drive.StepError {
		return &drive.StepError{Scenario: "x", Index: i, Step: steps[i], Err: drive.ErrUnsupported}
	}
	tests := []struct {
		name       string
		s          scenario.Scenario
		stop       *drive.StepError
		consistent bool
		fail       string // a substring of the failure; "" passes
	}{
		{"plain consistent", plain, nil, true, ""},
		{"plain differs", plain, nil, false, "the new server differs"},
		{"plain stops", plain, stopAt(1), false, "no KnownNewStop names it"},
		{"known stops there", known, stopAt(1), false, ""},
		{"known stops elsewhere", known, stopAt(2), false, "KnownNewStop names step 1"},
		{"known now consistent", known, nil, true, "remove KnownNewStop"},
		{"known runs on and differs", known, nil, false, "runs past step 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := judgeDiff(tt.s, tt.stop, tt.consistent)
			switch {
			case tt.fail == "" && err != nil:
				t.Fatalf("failed: %v", err)
			case tt.fail != "" && (err == nil || !strings.Contains(err.Error(), tt.fail)):
				t.Fatalf("got %v, want a failure containing %q", err, tt.fail)
			}
		})
	}
}
