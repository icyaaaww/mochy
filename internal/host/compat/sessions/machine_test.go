package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/store"
)

// GET /machine answers as the old route: 200 {"machine_id"} of the mounted
// machine for the caller's branch, and 403 forbidden for any branch the
// caller cannot reach, unknown ones included (old chatService.ownedBranch
// folds not-found into forbidden).
func TestMountedMachine(t *testing.T) {
	cases := []struct {
		name, path string
		ownerErr   error
		want       int
		body       map[string]string
	}{
		{"own branch", "/v1/sessions/b1/machine", nil, 200, map[string]string{"machine_id": ""}},
		{"mounted", "/v1/sessions/b2/machine", nil, 200, map[string]string{"machine_id": "m1"}},
		{"foreign", "/v1/sessions/bx/machine", nil, 403, map[string]string{"error": "forbidden"}},
		{"unknown", "/v1/sessions/b9/machine", nil, 403, map[string]string{"error": "forbidden"}},
		{"deleted", "/v1/sessions/b1/machine", kit.ErrNoBranch, 403, map[string]string{"error": "forbidden"}},
		{"store down", "/v1/sessions/b1/machine", errors.New("db down"), 500, map[string]string{"error": "internal error"}},
		{"malformed", "/v1/sessions/a:b/machine", nil, 403, map[string]string{"error": "forbidden"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.ownerErr = c.ownerErr
			w.mounted["b2"] = "m1"
			var body map[string]string
			code := w.do(http.MethodGet, c.path, "", &body)
			if code != c.want || len(body) != len(c.body) {
				t.Fatalf("GET %s = %d %v, want %d %v", c.path, code, body, c.want, c.body)
			}
			for k, v := range c.body {
				if got, ok := body[k]; !ok || got != v {
					t.Fatalf("GET %s = %d %v, want %d %v", c.path, code, body, c.want, c.body)
				}
			}
		})
	}
}

// Port of TestMachineMount_MountAuthorizesWithoutSwitching,
// TestMachineMount_UnmountKeepsFocus, TestMachineMount_RejectedMountKeepsPreviousMount
// and TestMachineMount_RejectsForeignRevokedUnknownAndAnonymous at the old
// route: PUT {"machine_id"} mounts (or "" unmounts) and answers what is
// mounted now; a body without machine_id is 400; a machine or branch the
// caller does not own is 403 and the mount stays.
func TestSetMountedMachine(t *testing.T) {
	w := newWorld(t)
	var body map[string]string
	if code := w.do(http.MethodPut, "/v1/sessions/b1/machine", `{"machine_id":" m1 "}`, &body); code != 200 || body["machine_id"] != "m1" {
		t.Fatalf("mount = %d %v", code, body)
	}
	if w.mounted["b1"] != "m1" {
		t.Fatalf("mounted = %v", w.mounted)
	}
	if code := w.do(http.MethodPut, "/v1/sessions/b1/machine", `{"machine_id":"m9"}`, &body); code != 403 || body["error"] != "forbidden" {
		t.Fatalf("foreign machine = %d %v", code, body)
	}
	if w.mounted["b1"] != "m1" {
		t.Fatalf("a rejected mount changed the mount: %v", w.mounted)
	}
	if code := w.do(http.MethodPut, "/v1/sessions/bx/machine", `{"machine_id":"m1"}`, &body); code != 403 {
		t.Fatalf("foreign branch = %d %v", code, body)
	}
	for _, bad := range []string{`{}`, `{"machine_id":1}`, `{"machine_id":"m1","x":1}`, `not json`} {
		if code := w.do(http.MethodPut, "/v1/sessions/b1/machine", bad, &body); code != 400 || body["code"] != "invalid_request_body" {
			t.Fatalf("body %s = %d %v", bad, code, body)
		}
	}
	if code := w.do(http.MethodPut, "/v1/sessions/b1/machine", `{"machine_id":""}`, &body); code != 200 || body["machine_id"] != "" {
		t.Fatalf("unmount = %d %v", code, body)
	}
	if w.mounted["b1"] != "" {
		t.Fatalf("unmount left %v", w.mounted)
	}
	w.mountErr = errors.New("db down")
	if code := w.do(http.MethodPut, "/v1/sessions/b1/machine", `{"machine_id":"m1"}`, &body); code != 500 {
		t.Fatalf("store down = %d %v", code, body)
	}
}

type fakeSessionReadDB struct{ store.DB }

func (fakeSessionReadDB) Read(ctx context.Context, fn func(context.Context, store.Snapshot) error) error {
	return fn(ctx, nil)
}

func TestHiddenBranchMachineForbidden(t *testing.T) {
	w := newWorld(t)
	// Only b1 is visible in activity_entries; b2 is owned by the caller but hidden.
	w.branches = actapp.NewBranchAccess(fakeSessionReadDB{}, actapp.NewGetSessions(func(_ store.Snapshot, q actapp.SessionPage) ([]actapp.SessionEntry, error) {
		if q.Branch == "b1" {
			return []actapp.SessionEntry{{Tree: "t1", Branch: "b1"}}, nil
		}
		return nil, nil
	}))
	w.mounted["b2"] = "m1"
	var body map[string]string
	if code := w.do(http.MethodGet, "/v1/sessions/b1/machine", "", &body); code != 200 {
		t.Fatalf("visible GET machine = %d %v, want 200", code, body)
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b2/machine", "", &body); code != 403 {
		t.Fatalf("hidden GET machine = %d %v, want 403", code, body)
	}
	if code := w.do(http.MethodPut, "/v1/sessions/b2/machine", `{"machine_id":"m1"}`, &body); code != 403 {
		t.Fatalf("hidden PUT machine = %d %v, want 403", code, body)
	}
}
