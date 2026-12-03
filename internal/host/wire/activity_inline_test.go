package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The list's read-after-write cases (M52): the change a writer commits is
// in the list the moment its request returns, on both engines. A pin then
// an immediate reload shows the pin; a delete returning 204 then an
// immediate reload no longer lists the branch.
func TestActivityReadAfterWrite(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hi"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		r := p.send(p.chat("run-a", "", "hello"))
		p.waitEntry(r.thread, r.session, func(e oldEntry) bool { return e.LatestRun != nil && !e.Running })

		p.call(http.MethodPatch, sessions+r.session, map[string]any{"pinned": true}, http.StatusNoContent, nil)
		var a oldActivities
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
		if e, ok := a.entry(r.thread, r.session); !ok || !e.Pinned {
			t.Fatalf("right after the pin: entry %+v (found %v), want pinned", e, ok)
		}

		p.call(http.MethodDelete, sessions+r.session, nil, http.StatusNoContent, nil)
		a = oldActivities{}
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
		if e, ok := a.entry(r.thread, r.session); ok {
			t.Fatalf("right after the delete: still listed %+v", e)
		}
	})
}
