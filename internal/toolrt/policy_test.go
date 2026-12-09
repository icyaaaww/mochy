package toolrt_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
)

func TestPathPolicyNilAndEmptyAllowAll(t *testing.T) {
	var nilPolicy *toolrt.PathPolicy
	for _, p := range []*toolrt.PathPolicy{nilPolicy, {}} {
		if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathRead, ".agents/memories/a.md"); err != nil {
			t.Fatalf("cloud read: %v", err)
		}
		if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "anything/file.txt"); err != nil {
			t.Fatalf("cloud write: %v", err)
		}
		if err := p.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, "/tmp/out.txt"); err != nil {
			t.Fatalf("world write: %v", err)
		}
	}
}

func TestPathPolicyAllowOnlyCloudJail(t *testing.T) {
	p := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceCloud,
		Prefix: ".agents/memories",
	})

	allow := []string{
		".agents/memories",
		".agents/memories/",
		"/.agents/memories/global/summary.md",
		".agents/memories/sections/work/cards/c1.md",
		".agents/memories/sections/../global/summary.md",
	}
	for _, path := range allow {
		for _, op := range []toolrt.PathOp{toolrt.PathRead, toolrt.PathWrite} {
			if err := p.Check(toolrt.PathSpaceCloud, op, path); err != nil {
				t.Errorf("op=%d path=%q denied unexpectedly: %v", op, path, err)
			}
		}
	}

	deny := []string{
		"",
		".",
		"/",
		".agents",
		".agents/memories-backup/summary.md",
		".agents/memories/../secret.md",
		"../.agents/memories/a.md",
		".agents/memories/../../etc/passwd",
		`.agents\memories\a.md`,
		".agents/memories/a\x00b.md",
	}
	for _, path := range deny {
		for _, op := range []toolrt.PathOp{toolrt.PathRead, toolrt.PathWrite} {
			err := p.Check(toolrt.PathSpaceCloud, op, path)
			if !errors.Is(err, toolrt.ErrPathDenied) {
				t.Errorf("op=%d path=%q err=%v, want ErrPathDenied", op, path, err)
			}
		}
	}

	// A cloud-only jail must deny world paths (cross-space isolation).
	for _, op := range []toolrt.PathOp{toolrt.PathRead, toolrt.PathWrite} {
		if err := p.Check(toolrt.PathSpaceWorld, op, "/workspace/.agents/memories/a.md"); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("world op=%d err=%v, want ErrPathDenied", op, err)
		}
	}
}

func TestPathPolicyAllowOnlyWorldJail(t *testing.T) {
	p := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceWorld,
		Prefix: "/srv/data/memories",
	})

	for _, okPath := range []string{
		"/srv/data/memories",
		"/srv/data/memories/global/summary.md",
		"/srv/data/memories/a/../b.md",
	} {
		if err := p.Check(toolrt.PathSpaceWorld, toolrt.PathRead, okPath); err != nil {
			t.Errorf("read %q: %v", okPath, err)
		}
		if err := p.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, okPath); err != nil {
			t.Errorf("write %q: %v", okPath, err)
		}
	}

	for _, badPath := range []string{
		"",
		"/srv/data/memories2/a.md",
		"/srv/data/memories/../secret.md",
		"/etc/passwd",
		"relative/file.md",
		"/srv/data/memories/a\x00b",
	} {
		if err := p.Check(toolrt.PathSpaceWorld, toolrt.PathRead, badPath); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("read %q err=%v, want ErrPathDenied", badPath, err)
		}
	}

	// A world-only jail must deny cloud paths.
	if err := p.Check(toolrt.PathSpaceCloud, toolrt.PathRead, ".agents/memories/global/summary.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("cloud read err=%v, want ErrPathDenied", err)
	}
}

func TestPathPolicyDenyWriteWildcardAndFoldCase(t *testing.T) {
	cloudDeny := []toolrt.PathRule{
		{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories/global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories/_global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories/sections/*/summary.md", FoldCase: true},
	}
	cloudPolicy := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceCloud,
		Prefix: ".agents/memories",
	})
	cloudPolicy.DenyWrite = cloudDeny

	// Reading summaries stays allowed; writing summaries is denied; writing cards stays allowed.
	for _, readOK := range []string{
		".agents/memories/global/summary.md",
		".agents/memories/sections/work/summary.md",
		".agents/memories/global/cards/a.md",
	} {
		if err := cloudPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, readOK); err != nil {
			t.Errorf("cloud read %q denied: %v", readOK, err)
		}
	}
	for _, writeDeny := range []string{
		".agents/memories/global/summary.md",
		"/.agents/memories/global/summary.md",
		".agents/memories/global/Summary.md",
		".agents/memories/GLOBAL/SUMMARY.MD",
		".agents/memories/_global/summary.md",
		".agents/memories/sections/work/summary.md",
		".agents/memories/sections/new/summary.md",
		".agents/memories/sections/global/summary.md",
		".agents/memories/sections/Work/Summary.MD",
		".agents/memories/sections/proj/../work/summary.md",
	} {
		if err := cloudPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, writeDeny); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("cloud write %q err=%v, want ErrPathDenied", writeDeny, err)
		}
	}
	for _, writeOK := range []string{
		".agents/memories/global/cards/a.md",
		".agents/memories/sections/work/cards/b.md",
		".agents/memories/sections/work/cards/summary.md",
		".agents/memories/sections/summary.md",
	} {
		if err := cloudPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, writeOK); err != nil {
			t.Errorf("cloud write %q denied: %v", writeOK, err)
		}
	}

	worldPolicy := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceWorld,
		Prefix: "/srv/data/memories",
	})
	worldPolicy.DenyWrite = []toolrt.PathRule{
		{Space: toolrt.PathSpaceWorld, Prefix: "/srv/data/memories/global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceWorld, Prefix: "/srv/data/memories/_global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceWorld, Prefix: "/srv/data/memories/sections/*/summary.md", FoldCase: true},
	}
	if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, "/srv/data/memories/global/summary.md"); err != nil {
		t.Errorf("world summary read denied: %v", err)
	}
	for _, writeDeny := range []string{
		"/srv/data/memories/global/summary.md",
		"/srv/data/memories/global/Summary.md",
		"/srv/data/memories/Global/SUMMARY.md",
		"/srv/data/memories/sections/ops/summary.md",
		"/srv/data/memories/sections/new/summary.md",
		"/srv/data/memories/sections/ops/Summary.md",
	} {
		if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, writeDeny); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("world write %q err=%v, want ErrPathDenied", writeDeny, err)
		}
	}
	if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, "/srv/data/memories/global/cards/a.md"); err != nil {
		t.Errorf("world card write denied: %v", err)
	}

	// DenyWrite-only policy (empty AllowOnly) permits all reads and non-matching writes.
	denyOnly := &toolrt.PathPolicy{DenyWrite: cloudDeny}
	if err := denyOnly.Check(toolrt.PathSpaceCloud, toolrt.PathRead, "anything/anywhere.txt"); err != nil {
		t.Errorf("deny-only policy denied read: %v", err)
	}
	if err := denyOnly.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "notes/free.md"); err != nil {
		t.Errorf("deny-only policy denied unrelated write: %v", err)
	}
	if err := denyOnly.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, ".agents/memories/global/summary.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("deny-only policy write err=%v, want ErrPathDenied", err)
	}
	// Valid cloud paths containing literal backslashes outside denied roots must remain allowed.
	if err := denyOnly.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, `notes/literal\backslash.txt`); err != nil {
		t.Errorf("deny-only policy rejected valid cloud path with literal backslash: %v", err)
	}
	// FoldCase uses Unicode simple case folding (e.g. Kelvin sign '\u212a' folds
	// to 'k', and long s '\u017f' folds to 's' which strings.ToLower misses).
	unicodeDeny := &toolrt.PathPolicy{
		DenyWrite: []toolrt.PathRule{
			{Space: toolrt.PathSpaceCloud, Prefix: "dir/kelvin.md", FoldCase: true},
			{Space: toolrt.PathSpaceCloud, Prefix: "dir/summary.md", FoldCase: true},
		},
	}
	if err := unicodeDeny.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "dir/\u212aelvin.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("FoldCase failed to match Kelvin sign target: err=%v", err)
	}
	if err := unicodeDeny.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "dir/\u017fummary.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("FoldCase failed to match long-s Unicode fold target: err=%v", err)
	}
}

func TestPathPolicyAllowsSpace(t *testing.T) {
	var nilPolicy *toolrt.PathPolicy
	if !nilPolicy.AllowsSpace(toolrt.PathSpaceWorld) || !nilPolicy.AllowsSpace(toolrt.PathSpaceCloud) {
		t.Fatal("nil policy must allow all spaces")
	}
	denyOnly := &toolrt.PathPolicy{DenyWrite: []toolrt.PathRule{{Space: toolrt.PathSpaceCloud, Prefix: "a/b"}}}
	if !denyOnly.AllowsSpace(toolrt.PathSpaceWorld) || !denyOnly.AllowsSpace(toolrt.PathSpaceCloud) {
		t.Fatal("policy without AllowOnly must allow all spaces")
	}
	cloudOnly := toolrt.AllowOnlyPaths(toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories"})
	if cloudOnly.AllowsSpace(toolrt.PathSpaceWorld) {
		t.Fatal("cloud-only jail must not allow world space")
	}
	if !cloudOnly.AllowsSpace(toolrt.PathSpaceCloud) {
		t.Fatal("cloud-only jail must allow cloud space")
	}
	worldOnly := toolrt.AllowOnlyPaths(toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: "/data/memories"})
	if !worldOnly.AllowsSpace(toolrt.PathSpaceWorld) {
		t.Fatal("world-only jail must allow world space")
	}
	if worldOnly.AllowsSpace(toolrt.PathSpaceCloud) {
		t.Fatal("world-only jail must not allow cloud space")
	}
}

func TestPathPolicyBeginReadAndWriteCommitHelpers(t *testing.T) {
	ctx := t.Context()
	var nilPolicy *toolrt.PathPolicy
	if fn := nilPolicy.BeginReadCall(ctx, toolrt.ReadEvent{Space: toolrt.PathSpaceCloud, Target: "a.md"}); fn != nil {
		t.Fatal("nil policy BeginReadCall returned non-nil finish callback")
	}
	if err := nilPolicy.CheckCommit(ctx, nil, toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: "a.md"}); err != nil {
		t.Fatalf("nil policy CheckCommit = %v", err)
	}
	if fn := nilPolicy.CheckCommitFunc(toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: "a.md"}); fn != nil {
		t.Fatal("nil policy CheckCommitFunc returned non-nil")
	}
	ran := false
	if err := nilPolicy.CommitAround(ctx, toolrt.WriteCommit{}, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("nil policy CommitAround = (%v, ran=%v)", err, ran)
	}

	var gotRead toolrt.ReadEvent
	var gotMtime time.Time
	var gotCommit toolrt.WriteCommit
	wantMtime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pol := &toolrt.PathPolicy{
		BeginRead: func(_ context.Context, ev toolrt.ReadEvent) func(context.Context, time.Time) {
			gotRead = ev
			return func(_ context.Context, mt time.Time) { gotMtime = mt }
		},
		Commit: func(_ context.Context, _ store.Tx, ev toolrt.WriteCommit, publish func() error) error {
			gotCommit = ev
			if publish != nil {
				return publish()
			}
			return nil
		},
	}
	ev := toolrt.ReadEvent{Space: toolrt.PathSpaceWorld, WorldKey: "machine:o1/m1/", Target: "/mem/global/cards/a.md", StartedAt: wantMtime}
	finish := pol.BeginReadCall(ctx, ev)
	if finish == nil || gotRead != ev {
		t.Fatalf("BeginReadCall got (%v, %+v), want %+v", finish != nil, gotRead, ev)
	}
	finish(ctx, wantMtime)
	if !gotMtime.Equal(wantMtime) {
		t.Fatalf("finish mtime = %v, want %v", gotMtime, wantMtime)
	}
	wev := toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: ".agents/memories/global/cards/a.md"}
	if err := pol.CheckCommitFunc(wev)(ctx, nil); err != nil || gotCommit != wev {
		t.Fatalf("CheckCommitFunc got (%v, %+v), want %+v", err, gotCommit, wev)
	}
}
