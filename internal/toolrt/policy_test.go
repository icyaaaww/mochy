package toolrt_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

func TestPathPolicyWriteCheckHook(t *testing.T) {
	denySummaries := func(space toolrt.PathSpace, root string) func(context.Context, toolrt.PathSpace, string, []byte) error {
		return func(_ context.Context, sp toolrt.PathSpace, target string, data []byte) error {
			if sp != space {
				return nil
			}
			rel, ok := toolrt.RelUnderRoot(sp, target, root)
			if !ok {
				return nil
			}
			low := strings.ToLower(rel)
			if low == "global/summary.md" || (strings.HasPrefix(low, "sections/") && strings.HasSuffix(low, "/summary.md")) {
				return fmt.Errorf("%w: %q is read-only", toolrt.ErrPathDenied, target)
			}
			if data != nil && strings.Contains(string(data), "INVALID") {
				return fmt.Errorf("%w: invalid payload", toolrt.ErrPathDenied)
			}
			return nil
		}
	}

	cloudPolicy := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceCloud,
		Prefix: ".agents/memories",
	})
	cloudPolicy.WriteCheck = denySummaries(toolrt.PathSpaceCloud, ".agents/memories")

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
		".agents/memories/sections/work/summary.md",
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
	} {
		if err := cloudPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, writeOK); err != nil {
			t.Errorf("cloud write %q denied: %v", writeOK, err)
		}
	}
	if err := cloudPolicy.CheckWrite(t.Context(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/a.md", []byte("INVALID")); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("CheckWrite invalid payload err=%v, want ErrPathDenied", err)
	}
	if err := cloudPolicy.CheckWrite(t.Context(), toolrt.PathSpaceCloud, ".agents/memories/global/cards/a.md", []byte("valid")); err != nil {
		t.Errorf("CheckWrite valid payload err=%v, want nil", err)
	}

	worldPolicy := toolrt.AllowOnlyPaths(toolrt.PathRule{
		Space:  toolrt.PathSpaceWorld,
		Prefix: "/srv/data/memories",
	})
	worldPolicy.WriteCheck = denySummaries(toolrt.PathSpaceWorld, "/srv/data/memories")
	if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, "/srv/data/memories/global/summary.md"); err != nil {
		t.Errorf("world summary read denied: %v", err)
	}
	for _, writeDeny := range []string{
		"/srv/data/memories/global/summary.md",
		"/srv/data/memories/global/Summary.md",
		"/srv/data/memories/Global/SUMMARY.md",
		"/srv/data/memories/sections/ops/summary.md",
		"/srv/data/memories/sections/ops/Summary.md",
	} {
		if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, writeDeny); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("world write %q err=%v, want ErrPathDenied", writeDeny, err)
		}
	}
	if err := worldPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathWrite, "/srv/data/memories/global/cards/a.md"); err != nil {
		t.Errorf("world card write denied: %v", err)
	}

	// WriteCheck-only policy (empty AllowOnly) permits all reads and checks writes.
	writeOnly := &toolrt.PathPolicy{WriteCheck: denySummaries(toolrt.PathSpaceCloud, ".agents/memories")}
	if err := writeOnly.Check(toolrt.PathSpaceCloud, toolrt.PathRead, "anything/anywhere.txt"); err != nil {
		t.Errorf("write-only policy denied read: %v", err)
	}
	if err := writeOnly.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, ".agents/memories/global/summary.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Errorf("write-only policy write err=%v, want ErrPathDenied", err)
	}
}
