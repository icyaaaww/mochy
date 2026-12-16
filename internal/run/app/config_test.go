package app_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/data/skilldir"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// testRun is run id of branch b-id under cfg.
func testRun(t *testing.T, id kernel.RunID, cfg agentdomain.RunConfig) *rundomain.Record {
	t.Helper()
	body, err := agentapp.EncodeRunConfig(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &rundomain.Record{ID: id, Owner: "o", Tree: "t", Branch: kernel.BranchID("b-" + id),
		Kind: rundomain.KindUser, State: execdomain.StateLive,
		Config:  rundomain.ConfigSnapshot{Body: body, Mode: agentdomain.ModeAgent},
		Lineage: rundomain.Lineage{Root: id, RootBranch: "b-" + kernel.BranchID(id)}}
}

// lastRun serves Runs.Last for every branch.
type lastRun struct {
	r   *rundomain.Record
	err error
}

func (l lastRun) Last(context.Context, kernel.BranchID) (*rundomain.Record, error) { return l.r, l.err }
func (l lastRun) LastAgent(context.Context, kernel.TreeID, kernel.BranchID) (*rundomain.Record, error) {
	return nil, l.err
}

// capsFake makes every model visible with thinking off only.
type capsFake struct{}

func (capsFake) Capabilities(context.Context, kernel.OwnerID, modeldomain.ModelID) (modelapp.Capabilities, error) {
	c := modelapp.Capabilities{ContextWindow: 128000}
	c.Thinking.Levels = []kernel.ThinkingLevel{kernel.ThinkingOff}
	return c, nil
}

type groupsFake struct{}

func (groupsFake) KnownGroups([]string) error { return nil }

func newConfig(fg time.Duration, runs lastRun) runapp.Configs {
	agent := agentapp.NewResolveRunConfig(nil, nil, nil, capsFake{}, groupsFake{}, skilldir.Open(""), noUserSkills{})
	return runapp.Configs{Agents: agent, Runs: runs, FgWindow: fg}
}

// TestConfigWithoutSelection: continue and wake reuse the branch's last
// run's snapshot; a branch without one cannot be continued.
func TestConfigWithoutSelection(t *testing.T) {
	t.Parallel()
	prev := testRun(t, "r1", agentdomain.RunConfig{Mode: agentdomain.ModeChat, Model: "m1"})
	got, err := newConfig(0, lastRun{r: prev}).Resolve(t.Context(), "o", "b-r1", nil)
	if err != nil || !reflect.DeepEqual(got, prev.Config) {
		t.Fatalf("Resolve(nil) = %+v, %v; want %+v", got, err, prev.Config)
	}
	if _, err := newConfig(0, lastRun{}).Resolve(t.Context(), "o", "b0", nil); !errors.Is(err, agentdomain.ErrInvalidSpec) {
		t.Fatalf("no last run: %v, want ErrInvalidSpec", err)
	}
	boom := errors.New("boom")
	if _, err := newConfig(0, lastRun{err: boom}).Resolve(t.Context(), "o", "b0", nil); !errors.Is(err, boom) {
		t.Fatalf("store error: %v, want it passed through", err)
	}
}

// TestConfigWithPreset: an equal selection freezes an equal body with a
// stable hash; Mode comes from the body; FgWindow defaults to 2m.
func TestConfigWithPreset(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		preset string
		fg     time.Duration
		mode   agentdomain.Mode
		wantFg time.Duration
	}{
		{agentdomain.BuiltinPrefix + "chat", 0, agentdomain.ModeChat, runapp.DefaultFgWindow},
		{agentdomain.BuiltinPrefix + "agent", 5 * time.Minute, agentdomain.ModeAgent, 5 * time.Minute},
	} {
		cfg := newConfig(c.fg, lastRun{})
		sel := &runapp.AgentSelection{PresetID: c.preset, Model: "m1"}
		a, err := cfg.Resolve(t.Context(), "o", "b1", sel)
		if err != nil {
			t.Fatalf("%s: %v", c.preset, err)
		}
		b, err := cfg.Resolve(t.Context(), "o", "b1", sel)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(a.Body)
		if !bytes.Equal(a.Hash, sum[:]) || !bytes.Equal(a.Hash, b.Hash) || !bytes.Equal(a.Body, b.Body) {
			t.Errorf("%s: hash %x / %x, body sum %x", c.preset, a.Hash, b.Hash, sum)
		}
		if a.Mode != c.mode || a.FgWindow != c.wantFg {
			t.Errorf("%s: %+v", c.preset, a)
		}
		rc, err := agentapp.DecodeRunConfig(a.Body)
		if err != nil || rc.Model != "m1" {
			t.Errorf("%s: body model %q, %v", c.preset, rc.Model, err)
		}
	}
	bad := &runapp.AgentSelection{Model: "m1"}
	if _, err := newConfig(0, lastRun{}).Resolve(t.Context(), "o", "b1", bad); !errors.Is(err, agentdomain.ErrInvalidSpec) {
		t.Fatalf("no preset or draft: %v, want ErrInvalidSpec", err)
	}
}

// noUserSkills is a user without skills.
type noUserSkills struct{}

func (noUserSkills) List(context.Context, kernel.OwnerID) ([]agentapp.SkillFile, error) {
	return nil, nil
}
func (noUserSkills) Read(context.Context, kernel.OwnerID, agentdomain.SkillName) ([]byte, bool, error) {
	return nil, false, nil
}
