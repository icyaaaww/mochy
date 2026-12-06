package toolrt_test

import (
	"errors"
	"testing"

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
