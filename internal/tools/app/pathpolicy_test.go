//go:build darwin || linux

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

func TestPathPolicyEnforcedAcrossFileAndCloudTools(t *testing.T) {
	ctx := context.Background()
	sp := newMemSpace()
	sp.seed(".agents/memories/global/summary.md", "hello memory\n")
	sp.seed("notes/todo.txt", "buy milk\n")

	worldDir := t.TempDir()
	w, err := execenv.NewRootWorld(worldDir)
	if err != nil {
		t.Fatal(err)
	}
	memTarget, err := w.FS().Resolve(ctx, "mem/card.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.FS().Write(ctx, memTarget, []byte("local mem\n"), execenv.CreateIfAbsent()); err != nil {
		t.Fatal(err)
	}
	otherTarget, err := w.FS().Resolve(ctx, "other/note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.FS().Write(ctx, otherTarget, []byte("other\n"), execenv.CreateIfAbsent()); err != nil {
		t.Fatal(err)
	}

	clk := wallclock.Clock{}
	tools := append(
		app.GeneralTools(app.GeneralDeps{CloudSpace: sp, Clock: clk}),
		app.CloudTools(app.CloudDeps{Space: sp, Clock: clk, MaxFileSize: 1 << 20, Delete: true})...,
	)
	cat, err := app.RegisterTools(ctx, app.Deps{Clock: clk}, tools)
	if err != nil {
		t.Fatal(err)
	}
	sel := tool.Selection{Mode: "agent", Groups: []string{"fs", domain.GroupS3}}

	call := func(policy *toolrt.PathPolicy, files *tool.FileContext, name string, args map[string]any) toolrt.Outcome {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		o, err := cat.Execute(ctx, toolrt.Invocation{
			Scope: toolrt.Scope{
				Owner: owner, Run: "r1", Selection: sel, World: w,
				Files: files, PathPolicy: policy,
			},
			Name: name, Args: string(raw),
		})
		if err != nil {
			t.Fatalf("%s: execute error %v", name, err)
		}
		return o
	}

	// 1. Librarian jail: AllowOnly on cloud .agents/memories and world mem/
	// covers reads, writes, edits, deletes, and both endpoints of cloud_push/cloud_pull.
	jail := toolrt.AllowOnlyPaths(
		toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories"},
		toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem"},
	)

	// Reads outside the jail are denied; reads inside succeed.
	if o := call(jail, nil, app.ToolReadFile, map[string]any{"file_path": "space:/notes/todo.txt"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud Read outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolReadFile, map[string]any{"file_path": worldDir + "/other/note.txt"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed world Read outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/summary.md"}); o.IsError {
		t.Fatalf("jailed cloud Read inside root failed: %v", o.Err)
	}
	if o := call(jail, nil, app.ToolGlob, map[string]any{"path": "space:/notes", "pattern": "**/*"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud Glob outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolGlob, map[string]any{"path": "space:/.agents/memories", "pattern": "**/*.md"}); o.IsError {
		t.Fatalf("jailed cloud Glob inside root = %+v", o)
	} else {
		wantText(t, o, false, "summary.md")
	}
	if o := call(jail, nil, app.ToolGlob, map[string]any{"path": worldDir + "/other", "pattern": "**/*"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed world Glob outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolGrep, map[string]any{"path": worldDir + "/other", "pattern": "other"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed world Grep outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, string(domain.ToolCloudTree), map[string]any{"path": "notes"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_tree outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, string(domain.ToolCloudTree), map[string]any{"path": ".agents/memories"}); o.IsError {
		t.Fatalf("jailed cloud_tree inside root failed: %v", o.Err)
	}

	// Write outside cloud and world roots is denied; Write inside succeeds.
	if o := call(jail, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/notes/new.txt", "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud Write outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolWriteFile, map[string]any{"file_path": worldDir + "/other/new.txt", "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed world Write outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/.agents/memories/global/new.md", "content": "ok"}); o.IsError {
		t.Fatalf("jailed cloud Write inside root failed: %v", o.Err)
	}
	if o := call(jail, nil, app.ToolWriteFile, map[string]any{"file_path": worldDir + "/mem/new.md", "content": "ok"}); o.IsError {
		t.Fatalf("jailed world Write inside root failed: %v", o.Err)
	}

	// Edit outside cloud and world roots is denied even when file state is already read.
	outsideCloudRead := call(nil, nil, app.ToolReadFile, map[string]any{"file_path": "space:/notes/todo.txt"})
	outsideWorldRead := call(nil, nil, app.ToolReadFile, map[string]any{"file_path": worldDir + "/other/note.txt"})
	if outsideCloudRead.IsError || outsideWorldRead.IsError {
		t.Fatalf("unrestricted precondition reads failed: cloud=%v world=%v", outsideCloudRead.Err, outsideWorldRead.Err)
	}
	fc := tool.Collect([]tool.FileResult{
		{CallID: "c-cloud", State: outsideCloudRead.File},
		{CallID: "c-world", State: outsideWorldRead.File},
	})
	if o := call(jail, fc, app.ToolEditFile, map[string]any{
		"file_path": "space:/notes/todo.txt", "old_string": "buy", "new_string": "skip",
	}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud Edit outside root = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, fc, app.ToolEditFile, map[string]any{
		"file_path": worldDir + "/other/note.txt", "old_string": "other", "new_string": "changed",
	}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed world Edit outside root = %+v, want ErrPathDenied", o)
	}

	// delete_object outside cloud root is denied.
	if o := call(jail, nil, string(domain.ToolDeleteObject), map[string]any{"s3_key": "notes/todo.txt"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed delete_object outside root = %+v, want ErrPathDenied", o)
	}

	// cloud_push: directional single-bad-endpoint checks (both source and dest enforced).
	if o := call(jail, nil, string(domain.ToolCloudPush), map[string]any{"path": worldDir + "/mem/card.md", "dest": "notes/pushed.md"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_push valid world -> outside cloud = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, string(domain.ToolCloudPush), map[string]any{"path": worldDir + "/other/note.txt", "dest": ".agents/memories/global/pushed.md"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_push outside world -> valid cloud = %+v, want ErrPathDenied", o)
	}

	// cloud_pull: directional single-bad-endpoint checks (both source and dest enforced).
	if o := call(jail, nil, string(domain.ToolCloudPull), map[string]any{"path": ".agents/memories/global/summary.md", "dest": worldDir + "/other"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_pull valid cloud -> outside world = %+v, want ErrPathDenied", o)
	}
	if o := call(jail, nil, string(domain.ToolCloudPull), map[string]any{"path": "notes/todo.txt", "dest": worldDir + "/mem"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_pull outside cloud -> valid world = %+v, want ErrPathDenied", o)
	}

	// 2. A commit check that refuses: the write is reported as refused by the
	// policy, not as a file changed since read, and nothing lands.
	refused := toolrt.AllowOnlyPaths(
		toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories"},
		toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem"},
	)
	refused.Commit = func(context.Context, store.Tx, func() error) error {
		return fmt.Errorf("%w: slot lost", toolrt.ErrPathDenied)
	}
	if o := call(refused, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/.agents/memories/global/late.md", "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("refused cloud Write = %+v, want ErrPathDenied", o)
	}
	if _, ok := sp.contentOf(".agents/memories/global/late.md"); ok {
		t.Fatal("a refused cloud write landed")
	}
	if o := call(refused, nil, app.ToolWriteFile, map[string]any{"file_path": worldDir + "/mem/late.md", "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("refused world Write = %+v, want ErrPathDenied", o)
	}
	if _, err := os.Stat(worldDir + "/mem/late.md"); !os.IsNotExist(err) {
		t.Fatalf("a refused world write landed: %v", err)
	}

	// 3. A WriteCheck hook that rejects invalid bytes before commit:
	// nothing lands on either Cloud or World, and ErrPathDenied is returned.
	validated := toolrt.AllowOnlyPaths(
		toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories"},
		toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem"},
	)
	validated.WriteCheck = func(_ context.Context, _ toolrt.PathSpace, _ string, data []byte) error {
		if data != nil && string(data) == "invalid" {
			return fmt.Errorf("%w: invalid card body", toolrt.ErrPathDenied)
		}
		return nil
	}
	if o := call(validated, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/bad.md", "content": "invalid"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("validated cloud Write = %+v, want ErrPathDenied", o)
	}
	if _, ok := sp.contentOf(".agents/memories/global/cards/bad.md"); ok {
		t.Fatal("an invalid cloud write landed")
	}
	if o := call(validated, nil, app.ToolWriteFile, map[string]any{"file_path": worldDir + "/mem/bad.md", "content": "invalid"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("validated world Write = %+v, want ErrPathDenied", o)
	}
	if _, err := os.Stat(worldDir + "/mem/bad.md"); !os.IsNotExist(err) {
		t.Fatalf("an invalid world write landed: %v", err)
	}
}
