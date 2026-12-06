package tool_test

import (
	"context"
	"errors"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/memory/tool"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// The slice reader is in the internal group no client lists, and it reads nothing
// for a run that does not hold the owner's maintenance slot, or for a branch
// other than the slot's source.
func TestMaintenanceSliceToolMetadataAndAuthorization(t *testing.T) {
	matrix.Run(t, []store.Migrations{memorydata.Migrations()}, func(t *testing.T, db store.DB) {
		svc := app.New(domain.DefaultConfig(), app.Deps{DB: db, Bind: memorydata.Binder(db), ReadBind: memorydata.ReadBinder(db)})
		tools := tool.MaintenanceTools(svc)
		if len(tools) != 1 {
			t.Fatalf("MaintenanceTools len = %d, want 1", len(tools))
		}
		info, err := tools[0].Info(t.Context())
		if err != nil || info.Name != tool.ToolReadSlice {
			t.Fatalf("Info = %v, %v; want %q", info, err, tool.ToolReadSlice)
		}
		if tr := tools[0].Traits(); tr.Group != toolsdomain.GroupInternal || tr.EveryRun {
			t.Fatalf("Traits = %+v, want the internal group a selection must name", tr)
		}
		inv := tools[0].(einotool.InvokableTool)
		read := func(run, branch string) error {
			_, err := inv.InvokableRun(t.Context(), `{"branch_id":"`+branch+`","from_seq":2}`,
				toolrt.WithScope(toolrt.Scope{Owner: "o1", Run: kernel.RunID(run)}))
			return err
		}
		if err := read("r-other", "b1"); !errors.Is(err, app.ErrUnauthorizedSlice) {
			t.Fatalf("read without a slot = %v, want ErrUnauthorizedSlice", err)
		}
		if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
			ok, err := memorydata.NewV2Store(tx, db.Engine()).TryAcquireActiveRun("o1", domain.DefaultScopeID, "r-lib",
				domain.ActiveTarget{Branch: "b1", ToSeq: 5}, 0)
			if err == nil && !ok {
				t.Fatal("slot not acquired")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := read("r-other", "b1"); !errors.Is(err, app.ErrUnauthorizedSlice) {
			t.Fatalf("read by a run that does not hold the slot = %v, want ErrUnauthorizedSlice", err)
		}
		if err := read("r-lib", "b2"); !errors.Is(err, app.ErrUnauthorizedSlice) {
			t.Fatalf("read of another branch = %v, want ErrUnauthorizedSlice", err)
		}
	})
}
