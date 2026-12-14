//go:build darwin || linux

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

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
	for _, name := range []string{domain.ToolGetDownloadURL, domain.ToolGetObjectInfo} {
		if o := call(jail, nil, name, map[string]any{"s3_key": "notes/todo.txt"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
			t.Fatalf("%s outside root = %+v, want ErrPathDenied", name, o)
		}
		if o := call(jail, nil, name, map[string]any{"s3_key": ".agents/memories/global/summary.md"}); o.IsError {
			t.Fatalf("%s inside root = %+v", name, o)
		}
	}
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
	// A space reference is checked as the path it names.
	if o := call(jail, nil, string(domain.ToolCloudTree), map[string]any{"path": "space:/.agents/memories"}); o.IsError {
		t.Fatalf("jailed cloud_tree of a space reference inside root failed: %v", o.Err)
	} else {
		wantText(t, o, false, "summary.md")
	}
	if o := call(jail, nil, string(domain.ToolCloudTree), map[string]any{"path": "space:/notes"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
		t.Fatalf("jailed cloud_tree of a space reference outside root = %+v, want ErrPathDenied", o)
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
	refused.Commit = func(context.Context, store.Tx, toolrt.WriteCommit, func() error) error {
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

	// 3. Declarative DenyWrite (single-segment wildcard + FoldCase) rejects
	// summary writes across Write, Edit, and cloud_push on both Cloud and World,
	// while keeping summary reads and card writes open.
	denyPol := toolrt.AllowOnlyPaths(
		toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories"},
		toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem"},
	)
	denyPol.DenyWrite = []toolrt.PathRule{
		{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories/global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceCloud, Prefix: ".agents/memories/sections/*/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem/global/summary.md", FoldCase: true},
		{Space: toolrt.PathSpaceWorld, Prefix: worldDir + "/mem/sections/*/summary.md", FoldCase: true},
	}
	for _, p := range []string{
		"space:/.agents/memories/global/summary.md",
		"space:/.agents/memories/Global/Summary.md",
		"space:/.agents/memories/sections/new/summary.md",
		"space:/.agents/memories/sections/global/summary.md",
	} {
		if o := call(denyPol, nil, app.ToolWriteFile, map[string]any{"file_path": p, "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
			t.Fatalf("DenyWrite cloud Write %s = %+v, want ErrPathDenied", p, o)
		}
		if o := call(denyPol, nil, app.ToolEditFile, map[string]any{"file_path": p, "old_string": "a", "new_string": "b"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
			t.Fatalf("DenyWrite cloud Edit %s = %+v, want ErrPathDenied", p, o)
		}
	}
	for _, p := range []string{
		worldDir + "/mem/global/summary.md",
		worldDir + "/mem/Global/Summary.md",
		worldDir + "/mem/sections/new/summary.md",
	} {
		if o := call(denyPol, nil, app.ToolWriteFile, map[string]any{"file_path": p, "content": "x"}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
			t.Fatalf("DenyWrite world Write %s = %+v, want ErrPathDenied", p, o)
		}
	}
	// cloud_push targeting a denied summary path is also blocked.
	if err := os.WriteFile(worldDir+"/mem/src.md", []byte("push"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{
		".agents/memories/global/summary.md",
		".agents/memories/Global/Summary.md",
		".agents/memories/sections/new/summary.md",
	} {
		if o := call(denyPol, nil, string(domain.ToolCloudPush), map[string]any{"path": worldDir + "/mem/src.md", "dest": dest}); !o.IsError || !errors.Is(o.Err, toolrt.ErrPathDenied) {
			t.Fatalf("DenyWrite cloud_push -> %s = %+v, want ErrPathDenied", dest, o)
		}
	}
	// Reading denied summary and writing a card remain permitted.
	if o := call(denyPol, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/summary.md"}); o.IsError {
		t.Fatalf("DenyWrite blocked summary read: %+v", o)
	}
	if o := call(denyPol, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/.agents/memories/sections/new/cards/ok.md", "content": "ok"}); o.IsError {
		t.Fatalf("DenyWrite blocked card write: %+v", o)
	}

	// 4. OnRead & WriteCommit hooks: OnRead fires ONLY on non-empty delivered
	// reads (excluding empty files, past-EOF, RepeatRead, errors, Glob/Grep),
	// and WriteCommit fires across Write, Edit, cloud_push, and delete_object.
	sp.seed(".agents/memories/global/cards/empty.md", "")
	sp.seed(".agents/memories/global/cards/card.md", "hello card\n")
	var readHits []string
	var commitHits []toolrt.WriteCommit
	obsPol := &toolrt.PathPolicy{
		OnRead: func(_ context.Context, ev toolrt.ReadEvent) {
			readHits = append(readHits, ev.Target)
		},
		Commit: func(_ context.Context, _ store.Tx, ev toolrt.WriteCommit, publish func() error) error {
			commitHits = append(commitHits, ev)
			if publish != nil {
				return publish()
			}
			return nil
		},
	}
	// Empty file -> delivered=false -> finish NOT called.
	if o := call(obsPol, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/empty.md"}); o.IsError {
		t.Fatalf("empty cloud Read failed: %+v", o)
	}
	// Past-EOF -> delivered=false -> finish NOT called.
	if o := call(obsPol, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/card.md", "offset": 99}); o.IsError {
		t.Fatalf("past-EOF cloud Read failed: %+v", o)
	}
	if len(readHits) != 0 {
		t.Fatalf("empty/past-EOF reads wrongly fired OnRead: %v", readHits)
	}
	// Non-empty card read -> OnRead called once; RepeatRead -> NOT called again.
	firstCardRead := call(obsPol, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/card.md"})
	if firstCardRead.IsError {
		t.Fatalf("card Read failed: %+v", firstCardRead)
	}
	fcCard := tool.Collect([]tool.FileResult{{CallID: "c1", State: firstCardRead.File}})
	if o := call(obsPol, fcCard, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/card.md"}); o.IsError {
		t.Fatalf("repeat card Read failed: %+v", o)
	}
	// Glob/Grep never trigger OnRead.
	if o := call(obsPol, nil, app.ToolGlob, map[string]any{"path": "space:/.agents/memories", "pattern": "**/*.md"}); o.IsError {
		t.Fatalf("Glob failed: %+v", o)
	}
	if len(readHits) != 1 || readHits[0] != ".agents/memories/global/cards/card.md" {
		t.Fatalf("OnRead hits = %v, want single card.md hit", readHits)
	}
	// cloud_push, delete_object, Write, and Edit all invoke WriteCommit with
	// exact Space and Target across both Cloud and World.
	if o := call(obsPol, nil, string(domain.ToolCloudPush), map[string]any{"path": worldDir + "/mem/src.md", "dest": ".agents/memories/global/cards/pushed.md"}); o.IsError {
		t.Fatalf("cloud_push failed: %+v", o)
	}
	if o := call(obsPol, nil, string(domain.ToolDeleteObject), map[string]any{"s3_key": ".agents/memories/global/cards/pushed.md"}); o.IsError {
		t.Fatalf("delete_object failed: %+v", o)
	}
	if o := call(obsPol, nil, app.ToolWriteFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/cloud-w.md", "content": "alpha\n"}); o.IsError {
		t.Fatalf("cloud Write failed: %+v", o)
	}
	rCloudW := call(obsPol, nil, app.ToolReadFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/cloud-w.md"})
	if rCloudW.IsError {
		t.Fatalf("cloud Read for Edit failed: %+v", rCloudW)
	}
	fcCloudW := tool.Collect([]tool.FileResult{{CallID: "cw", State: rCloudW.File}})
	if o := call(obsPol, fcCloudW, app.ToolEditFile, map[string]any{"file_path": "space:/.agents/memories/global/cards/cloud-w.md", "old_string": "alpha", "new_string": "beta"}); o.IsError {
		t.Fatalf("cloud Edit failed: %+v", o)
	}
	worldCardPath := worldDir + "/mem/global/cards/world-w.md"
	if o := call(obsPol, nil, app.ToolWriteFile, map[string]any{"file_path": worldCardPath, "content": "one\n"}); o.IsError {
		t.Fatalf("world Write failed: %+v", o)
	}
	rWorldW := call(obsPol, nil, app.ToolReadFile, map[string]any{"file_path": worldCardPath})
	if rWorldW.IsError {
		t.Fatalf("world Read for Edit failed: %+v", rWorldW)
	}
	fcWorldW := tool.Collect([]tool.FileResult{{CallID: "ww", State: rWorldW.File}})
	editWorldW := call(obsPol, fcWorldW, app.ToolEditFile, map[string]any{"file_path": worldCardPath, "old_string": "one", "new_string": "two"})
	if editWorldW.IsError {
		t.Fatalf("world Edit failed: %+v", editWorldW)
	}
	fcWorldAfterEdit := tool.Collect([]tool.FileResult{{CallID: "we", State: editWorldW.File}})
	wantCommits := []struct {
		space  toolrt.PathSpace
		target string
	}{
		{toolrt.PathSpaceCloud, ".agents/memories/global/cards/pushed.md"},
		{toolrt.PathSpaceCloud, ".agents/memories/global/cards/pushed.md"},
		{toolrt.PathSpaceCloud, ".agents/memories/global/cards/cloud-w.md"},
		{toolrt.PathSpaceCloud, ".agents/memories/global/cards/cloud-w.md"},
		{toolrt.PathSpaceWorld, worldCardPath},
		{toolrt.PathSpaceWorld, worldCardPath},
	}
	if len(commitHits) != len(wantCommits) {
		t.Fatalf("WriteCommit hits count = %d (%+v), want %d", len(commitHits), commitHits, len(wantCommits))
	}
	for i, w := range wantCommits {
		if commitHits[i].Space != w.space || commitHits[i].Target != w.target {
			t.Fatalf("WriteCommit[%d] = (%v, %q), want (%v, %q)", i, commitHits[i].Space, commitHits[i].Target, w.space, w.target)
		}
	}

	// 5. OnRead MUST run strictly after lockFile is released:
	// writing to the exact same path inside OnRead must succeed without deadlock.
	reentrantDone := make(chan error, 1)
	reentrantPol := &toolrt.PathPolicy{
		OnRead: func(_ context.Context, _ toolrt.ReadEvent) {
			go func() {
				o := call(&toolrt.PathPolicy{}, fcWorldAfterEdit, app.ToolWriteFile, map[string]any{
					"file_path": worldCardPath,
					"content":   "updated-inside-onread\n",
				})
				if o.IsError {
					reentrantDone <- fmt.Errorf("write inside OnRead failed: %+v", o)
					return
				}
				reentrantDone <- nil
			}()
			select {
			case err := <-reentrantDone:
				if err != nil {
					t.Errorf("reentrant write inside OnRead: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Errorf("deadlock: OnRead ran while lockFile was still held")
			}
		},
	}
	if o := call(reentrantPol, nil, app.ToolReadFile, map[string]any{"file_path": worldCardPath}); o.IsError {
		t.Fatalf("world Read with reentrant finish failed: %+v", o)
	}
}
