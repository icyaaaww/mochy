package activity

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

const (
	me     kernel.OwnerID  = "u1"
	branch kernel.BranchID = "b1"
	tree   kernel.TreeID   = "t1"
)

// fake is every use case the routes call, recording the calls.
type fake struct {
	owner   kernel.OwnerID
	treeErr error
	markErr error
	list    actdomain.Snapshot
	calls   []string
	acked   []kernel.RunID
	ackTree kernel.TreeID
}

func newFake() *fake {
	e := actdomain.Entry{Owner: me, Tree: tree, Branch: branch, Title: "hello", Listed: true}
	return &fake{owner: me, list: actdomain.Snapshot{Trees: []actdomain.TreeView{{Tree: tree, Version: 3,
		Items: []actdomain.ListItem{actdomain.NewListItem(e, actdomain.ReadReceipt{})}}}}}
}

func (f *fake) deps() *deps {
	return &deps{clk: wallclock.Clock{}, list: listFake{f}, read: readFake{f}, unread: unreadFake{f}, ack: ackFake{f}, branch: f,
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func (f *fake) BranchTree(_ context.Context, b kernel.BranchID) (kernel.OwnerID, kernel.TreeID, error) {
	f.calls = append(f.calls, "tree "+string(b))
	if f.treeErr != nil || b != branch {
		return "", "", kit.ErrNoBranch
	}
	return f.owner, tree, nil
}

type listFake struct{ f *fake }

func (l listFake) Do(context.Context, kernel.Principal) (actdomain.Snapshot, error) {
	return l.f.list, nil
}

type readFake struct{ f *fake }

func (r readFake) Ended(_ context.Context, _ kernel.Principal, b kernel.BranchID) error {
	r.f.calls = append(r.f.calls, "read "+string(b))
	return r.f.markErr
}

type unreadFake struct{ f *fake }

func (u unreadFake) Do(_ context.Context, _ kernel.Principal, b kernel.BranchID) error {
	u.f.calls = append(u.f.calls, "unread "+string(b))
	return u.f.markErr
}

type ackFake struct{ f *fake }

func (a ackFake) Do(_ context.Context, _ kernel.Principal, t kernel.TreeID, runs []kernel.RunID) error {
	a.f.calls = append(a.f.calls, "ack "+string(t))
	a.f.ackTree, a.f.acked = t, runs
	return a.f.markErr
}

// serve sends one request as me through the routes of d.
func serve(t *testing.T, d *deps, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	d.register(mux)
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: me}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
