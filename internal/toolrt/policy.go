package toolrt

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// ErrPathDenied is returned when a run's PathPolicy forbids an operation on a
// target path.
var ErrPathDenied = errors.New("toolrt: path denied by run policy")

// PathSpace distinguishes execution-world (OS/sandbox) paths from cloud-space
// relative paths so a policy rule for one space never matches the other.
type PathSpace uint8

const (
	PathSpaceWorld PathSpace = iota + 1
	PathSpaceCloud
)

// PathOp classifies whether a tool operation reads or mutates a path.
type PathOp uint8

const (
	PathRead PathOp = iota + 1
	PathWrite
)

// PathRule names one rooted subtree inside a PathSpace.
type PathRule struct {
	Space  PathSpace
	Prefix string
}

// PathPolicy is a per-run path access policy carried on Scope.
// A nil policy or an empty policy allows every path.
//
// When AllowOnly is non-empty, every read and write must fall inside at least
// one AllowOnly rule for the operation's PathSpace (fail-closed jail).
//
// When DenyWrite is non-empty, any PathWrite falling inside a matching
// DenyWrite rule for the operation's PathSpace is rejected with ErrPathDenied.
// DenyWrite takes precedence over AllowOnly when both are set.
//
// Commit, when set, must pass for each write the policy allows, at the
// moment the write is published: inside the transaction that publishes a
// cloud entry (tx set, publish nil), or around the step that puts a host
// file in place (tx nil), which it runs only when the check passes and
// while still holding what the check took. A refusal wraps ErrPathDenied
// and the write does not land.
type PathPolicy struct {
	AllowOnly []PathRule
	DenyWrite []PathRule
	Commit    func(ctx context.Context, tx store.Tx, publish func() error) error
}

// CheckCommit runs p's Commit check, if any, in tx, the transaction that
// publishes the write.
func (p *PathPolicy) CheckCommit(ctx context.Context, tx store.Tx) error {
	if p == nil || p.Commit == nil {
		return nil
	}
	return p.Commit(ctx, tx, nil)
}

// CommitAround runs publish under p's Commit check, or alone without one.
func (p *PathPolicy) CommitAround(ctx context.Context, publish func() error) error {
	if p == nil || p.Commit == nil {
		return publish()
	}
	return p.Commit(ctx, nil, publish)
}

// AllowOnlyPaths constructs a jail policy that permits reads and writes only
// within rules.
func AllowOnlyPaths(rules ...PathRule) *PathPolicy {
	return &PathPolicy{AllowOnly: append([]PathRule(nil), rules...)}
}

// DenyWritePaths constructs a policy that permits reads everywhere and rejects
// writes inside rules.
func DenyWritePaths(rules ...PathRule) *PathPolicy {
	return &PathPolicy{DenyWrite: append([]PathRule(nil), rules...)}
}

// Check verifies whether op on target in space is permitted by p.
func (p *PathPolicy) Check(space PathSpace, op PathOp, target string) error {
	if p == nil || (len(p.AllowOnly) == 0 && len(p.DenyWrite) == 0) {
		return nil
	}
	if op != PathRead && op != PathWrite {
		return fmt.Errorf("%w: unknown op %d", ErrPathDenied, op)
	}
	cleanTarget, ok := cleanPolicyPath(space, target)
	if !ok {
		if len(p.AllowOnly) > 0 || (op == PathWrite && len(p.DenyWrite) > 0) {
			return fmt.Errorf("%w: invalid path %q", ErrPathDenied, target)
		}
		return nil
	}
	if op == PathWrite {
		for _, rule := range p.DenyWrite {
			if rule.Space != space {
				continue
			}
			cleanPrefix, prefixOK := cleanPolicyPath(space, rule.Prefix)
			if !prefixOK {
				return fmt.Errorf("%w: invalid deny rule %q", ErrPathDenied, rule.Prefix)
			}
			if hasPathPrefix(cleanTarget, cleanPrefix) {
				return fmt.Errorf("%w: write to %q is forbidden", ErrPathDenied, target)
			}
		}
	}
	if len(p.AllowOnly) > 0 {
		for _, rule := range p.AllowOnly {
			if rule.Space != space {
				continue
			}
			cleanPrefix, prefixOK := cleanPolicyPath(space, rule.Prefix)
			if !prefixOK {
				continue
			}
			if hasPathPrefix(cleanTarget, cleanPrefix) {
				return nil
			}
		}
		return fmt.Errorf("%w: %q is outside allowed roots", ErrPathDenied, target)
	}
	return nil
}

// PathPolicyReq is the read-only context passed to a PathPolicyResolver when
// building a tool call's Scope.
type PathPolicyReq struct {
	Owner   kernel.OwnerID
	Tree    kernel.TreeID
	Branch  kernel.BranchID
	Run     kernel.RunID
	RunKind string
	Entries []wire.PathEntry
}

// PathPolicyResolver resolves the per-run PathPolicy placed on toolrt.Scope.
// It is an L0 seam implemented by higher contexts (for example, to jail
// maintenance runs to a root or deny writes from tainted branches) and wired
// into the run loop by the composition root.
type PathPolicyResolver interface {
	ResolvePathPolicy(ctx context.Context, req PathPolicyReq) (*PathPolicy, error)
}

func cleanPolicyPath(space PathSpace, raw string) (string, bool) {
	if strings.ContainsRune(raw, 0) {
		return "", false
	}
	switch space {
	case PathSpaceCloud:
		if strings.ContainsRune(raw, '\\') {
			return "", false
		}
		trimmed := strings.TrimLeft(raw, "/")
		if trimmed == "" {
			return "", true
		}
		c := path.Clean(trimmed)
		if c == "." {
			return "", true
		}
		if c == ".." || strings.HasPrefix(c, "../") {
			return "", false
		}
		return c, true
	case PathSpaceWorld:
		if raw == "" {
			return "", false
		}
		return filepath.ToSlash(filepath.Clean(raw)), true
	default:
		return "", false
	}
}

func hasPathPrefix(target, prefix string) bool {
	if prefix == "" {
		return true
	}
	if prefix == "/" {
		return strings.HasPrefix(target, "/")
	}
	return target == prefix || strings.HasPrefix(target, prefix+"/")
}
