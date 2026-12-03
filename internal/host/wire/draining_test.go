package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// The old chat answers 503 to a continue only once the process has the stop
// signal, which is Draining or Stopped; a process still booting reaches the
// run as usual. Routing does not depend on the storage engine, so one engine
// is enough. Serving is pinned by the continue tests.
func TestCompatChatDrainsOnlyAfterStop(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(t.Context(), matrix.Storage(t, store.EngineSQLite, Migrations()), Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	asm := New(catalog(nil), nil, &keyStore{}, Options{})
	plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
	for _, c := range []struct {
		state   hostdomain.State
		refused bool
	}{
		{hostdomain.StateBooting, false},
		{hostdomain.StateDraining, true},
		{hostdomain.StateStopped, true},
	} {
		ready := func() app.Readiness { return app.Readiness{State: string(c.state)} }
		rt, err := asm.Assemble(t.Context(), plan, db, ready)
		if err != nil {
			t.Fatalf("%s: Assemble: %v", c.state, err)
		}
		got := do(t, rt.Handler(), "POST", "/api/v1/chat", `{"sessionId":"b1","continue":true,"messages":[]}`, true)
		if refused := got == http.StatusServiceUnavailable; refused != c.refused {
			t.Errorf("%s: continue = %d, want refused %v", c.state, got, c.refused)
		}
		stop(t, rt)
	}
}
