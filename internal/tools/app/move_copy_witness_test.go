//go:build darwin || linux

package app_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// TestMoveAndCopyPropagateWitness verifies that single-file Move and Copy carry
// a valid read/write FileState witness to the destination (enabling immediate
// Edit or Delete without re-reading), while never fabricating a witness when
// the source was unread.
func TestMoveAndCopyPropagateWitness(t *testing.T) {
	sp := newExtendedSpace()
	sp.seed("docs/read.txt", "hello world\n")
	sp.seed("docs/unread.txt", "secret\n")

	atts := newMockAttachmentStore()
	atts.add("n1", 0, "att/note", "note.txt", "text/plain", []byte("alpha line\n"))
	atts.add("n1", 1, "att/unread", "unread.txt", "text/plain", []byte("beta line\n"))
	sp.attBodies["att/note"] = []byte("alpha line\n")

	e := newEnv(t, generalTools(app.GeneralDeps{
		CloudSpace:   sp,
		Images:       atts,
		Conversation: atts,
		Clock:        wallClock{},
	}))

	var results []tool.FileResult
	call := func(name string, a map[string]any) toolrt.Outcome {
		t.Helper()
		inv := e.inv(name, jsonArgs(a))
		inv.Branch = "b1"
		inv.Files = tool.Collect(results)
		o := e.exec(t, inv)
		results = append(results, tool.FileResult{CallID: string(inv.Exec), State: o.File, Notices: o.Notices})
		return o
	}

	// 1. World: Write -> Move -> Edit -> Delete succeeds without re-reading.
	wantText(t, call(app.ToolWriteFile, args("file_path", "w1.txt", "content", "one\n")), false, "created")
	wantText(t, call(domain.ToolMove, args("source", "w1.txt", "dest", "w2.txt")), false, `"moved_files":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "w2.txt", "old_string", "one", "new_string", "two")), false, "updated")
	wantText(t, call(app.ToolDeleteFile, args("file_path", "w2.txt")), false, "deleted")

	// 2. World: Write -> Copy -> Edit -> Delete succeeds; unread source -> Move/Copy still fails Delete.
	wantText(t, call(app.ToolWriteFile, args("file_path", "c1.txt", "content", "foo\n")), false, "created")
	wantText(t, call(domain.ToolCopy, args("source", "c1.txt", "dest", "c2.txt")), false, `"new":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "c2.txt", "old_string", "foo", "new_string", "bar")), false, "updated")
	wantText(t, call(app.ToolDeleteFile, args("file_path", "c2.txt")), false, "deleted")

	tgt, err := e.world.FS().Resolve(testCtx(t), "unread_local.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.world.FS().Write(testCtx(t), tgt, []byte("untouched\n"), execenv.Any()); err != nil {
		t.Fatal(err)
	}
	wantText(t, call(domain.ToolMove, args("source", "unread_local.txt", "dest", "unread_moved.txt")), false, `"moved_files":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "unread_moved.txt")), true, "not been read")

	// 3. Space: Read -> Move -> Edit -> Delete; Read -> Copy -> Edit; unread Space -> Move still fails Delete.
	wantText(t, call(app.ToolReadFile, args("file_path", "space:/docs/read.txt")), false, "hello world")
	wantText(t, call(domain.ToolMove, args("source", "space:/docs/read.txt", "dest", "space:/docs/moved.txt")), false, `"moved_files":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "space:/docs/moved.txt", "old_string", "hello", "new_string", "hi")), false, "updated")
	wantText(t, call(domain.ToolCopy, args("source", "space:/docs/moved.txt", "dest", "space:/docs/copied.txt")), false, `"new":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "space:/docs/copied.txt")), false, "deleted")

	wantText(t, call(domain.ToolMove, args("source", "space:/docs/unread.txt", "dest", "space:/docs/unread_moved.txt")), false, `"moved_files":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "space:/docs/unread_moved.txt")), true, "not been read")

	// 4. Cross-space and Attachment: Read attachment -> Copy to World & Space -> Edit succeeds; unread attachment -> Copy fails Edit.
	wantText(t, call(app.ToolReadFile, args("file_path", "attachment:/n1/0")), false, "alpha line")
	wantText(t, call(domain.ToolCopy, args("source", "attachment:/n1/0", "dest", "from_att.txt")), false, `"new":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "from_att.txt", "old_string", "alpha", "new_string", "gamma")), false, "updated")
	wantText(t, call(domain.ToolCopy, args("source", "attachment:/n1/0", "dest", "space:/docs/from_att.txt")), false, `"new":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "space:/docs/from_att.txt", "old_string", "alpha", "new_string", "delta")), false, "updated")

	// Space -> World and World -> Space carry witness.
	wantText(t, call(domain.ToolCopy, args("source", "space:/docs/from_att.txt", "dest", "pulled_att.txt")), false, `"new":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "pulled_att.txt", "old_string", "delta", "new_string", "omega")), false, "updated")
	wantText(t, call(domain.ToolCopy, args("source", "pulled_att.txt", "dest", "space:/docs/pushed_att.txt")), false, `"new":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "space:/docs/pushed_att.txt")), false, "deleted")

	// Unread attachment Copy must not authorize Edit.
	wantText(t, call(domain.ToolCopy, args("source", "attachment:/n1/1", "dest", "unread_att.txt")), false, `"new":1`)
	wantText(t, call(app.ToolEditFile, args("file_path", "unread_att.txt", "old_string", "beta", "new_string", "zeta")), true, "not been read")

	// Stale witness must NOT be laundered when source changed externally before Move/Copy.
	wantText(t, call(app.ToolWriteFile, args("file_path", "stale_src.txt", "content", "v1\n")), false, "created")
	staleTgt, err := e.world.FS().Resolve(testCtx(t), "stale_src.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.world.FS().Write(testCtx(t), staleTgt, []byte("external-v2\n"), execenv.Any()); err != nil {
		t.Fatal(err)
	}
	wantText(t, call(domain.ToolCopy, args("source", "stale_src.txt", "dest", "stale_copied.txt")), false, `"new":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "stale_copied.txt")), true, "not been read")
	wantText(t, call(domain.ToolMove, args("source", "stale_src.txt", "dest", "stale_moved.txt")), false, `"moved_files":1`)
	wantText(t, call(app.ToolDeleteFile, args("file_path", "stale_moved.txt")), true, "not been read")
}
