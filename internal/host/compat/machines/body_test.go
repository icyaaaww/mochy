package machines_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
)

// padded sends body as alice after spaces that make it n bytes.
func (f *fixture) padded(method, path, body string, n int) int {
	req := httptest.NewRequest(method, path, strings.NewReader(strings.Repeat(" ", n-len(body))+body))
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "alice", Subject: "alice-sub", DisplayName: "alice"}))
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Code
}

// The pairing confirmation and the rename read at most 16 KiB, as the old
// handler did: a body of exactly that size is taken, one byte more is the
// old 400 and the pairing stays open and the name unchanged.
func TestMachineBodyCaps(t *testing.T) {
	const limit = 16 << 10
	t.Run("confirm", func(t *testing.T) {
		f := newFixture(t, app.PairingConfig{})
		sp, _ := f.start(t)
		body := `{"code":"` + sp.Code.Display() + `"}`
		if code := f.padded(http.MethodPost, "/v1/machines/pair/confirm", body, limit+1); code != http.StatusBadRequest {
			t.Fatalf("over the cap = %d", code)
		}
		if code := f.padded(http.MethodPost, "/v1/machines/pair/confirm", body, limit); code != http.StatusOK {
			t.Fatalf("at the cap = %d: the refused body must leave the pairing open", code)
		}
	})
	t.Run("rename", func(t *testing.T) {
		f := newFixture(t, app.PairingConfig{})
		sp, priv := f.start(t)
		f.do(t, http.MethodPost, "/v1/machines/pair/confirm", "alice", map[string]string{"code": sp.Code.Display(), "name": "Work"}, nil)
		id := string(f.finalize(t, sp, priv))
		if code := f.padded(http.MethodPatch, "/v1/machines/"+id, `{"name":"Laptop"}`, limit+1); code != http.StatusBadRequest {
			t.Fatalf("over the cap = %d", code)
		}
		var list struct{ Machines []view }
		f.do(t, http.MethodGet, "/v1/machines", "alice", nil, &list)
		if len(list.Machines) != 1 || list.Machines[0].Name != "Work" {
			t.Fatalf("a refused rename changed %+v", list)
		}
		if code := f.padded(http.MethodPatch, "/v1/machines/"+id, `{"name":"Laptop"}`, limit); code != http.StatusOK {
			t.Fatalf("at the cap = %d", code)
		}
	})
}
