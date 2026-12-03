package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func machineProvider(id, machine string) map[string]any {
	return map[string]any{"id": id, "name": id, "base_url": "http://192.168.1.20:11434/v1",
		"supported_formats": []string{"openai"}, "execution_mode": "machine", "machine_id": machine, "api_key": "sk-m-0000"}
}

// Old TestProviderMachineMode_CreateRequiresAnActiveOwnMachine and model
// row 32: someone else's, a revoked and an unknown machine are 404
// MACHINE_NOT_FOUND and nothing is stored. No machine_id (the old 400) is
// a machine channel with no computer chosen, as the import writes one
// whose computer it does not pair: listed in machine mode
// without a machine_id.
func TestCompatProviderMachineCreate(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o = "alice"
		own := g.machine(t, o, "m-alice", false)
		old := g.machine(t, o, "m-old", true)
		bobs := g.machine(t, "bob", "m-bob", false)
		r := g.do(t, o, http.MethodPost, "/v1/providers", machineProvider("ollama", own)).want(t, "own machine", http.StatusCreated)
		if r.obj["execution_mode"] != "machine" || r.obj["machine_id"] != own {
			t.Fatalf("create %s", r.raw)
		}
		for _, tc := range []struct{ name, machine string }{
			{"another user's machine", bobs}, {"revoked machine", old}, {"unknown machine", "m-404"},
		} {
			r := g.do(t, o, http.MethodPost, "/v1/providers", machineProvider("p-"+tc.name, tc.machine))
			if r.code != http.StatusNotFound || r.obj["code"] != "MACHINE_NOT_FOUND" || r.obj["error"] != "machine not found" {
				t.Errorf("%s = %d %s", tc.name, r.code, r.raw)
			}
			if g.do(t, o, http.MethodGet, "/v1/providers", nil).find("p-"+tc.name) != nil {
				t.Errorf("%s: provider was stored", tc.name)
			}
		}
		r = g.do(t, o, http.MethodPost, "/v1/providers", machineProvider("none", "")).want(t, "no machine_id", http.StatusCreated)
		if _, has := r.obj["machine_id"]; has || r.obj["execution_mode"] != "machine" || r.obj["has_api_key"] != true {
			t.Fatalf("no machine_id body %s", r.raw)
		}
	})
}

// Old TestProviderMachineMode_UpdateValidatesTheResultingBinding: only a
// change of mode or machine is checked; a rejected rebind keeps the stored
// machine; a rename and a switch back to server pass after the machine was
// revoked.
func TestCompatProviderMachineUpdate(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o = "alice"
		own := g.machine(t, o, "m-alice", false)
		bobs := g.machine(t, "bob", "m-bob", false)
		g.do(t, o, http.MethodPost, "/v1/providers", map[string]any{"id": "p", "name": "p",
			"base_url": "http://192.168.1.20:11434/v1", "supported_formats": []string{"openai"}}).want(t, "seed", http.StatusCreated)
		r := g.do(t, o, http.MethodPut, "/v1/providers/p", map[string]any{"execution_mode": "machine"}).want(t, "no machine", http.StatusOK)
		if _, has := r.obj["machine_id"]; has || r.obj["execution_mode"] != "machine" {
			t.Fatalf("unbound %s", r.raw)
		}
		r = g.do(t, o, http.MethodPut, "/v1/providers/p", map[string]any{"execution_mode": "machine", "machine_id": own}).
			want(t, "to own machine", http.StatusOK)
		if r.obj["machine_id"] != own {
			t.Fatalf("switch %s", r.raw)
		}
		r = g.do(t, o, http.MethodPut, "/v1/providers/p", map[string]any{"machine_id": bobs})
		if r.code != http.StatusNotFound || r.obj["code"] != "MACHINE_NOT_FOUND" {
			t.Fatalf("rebind to bob's = %d %s", r.code, r.raw)
		}
		if p := g.do(t, o, http.MethodGet, "/v1/providers", nil).find("p"); p["machine_id"] != own {
			t.Fatalf("a rejected update changed the binding: %v", p)
		}
		if err := g.s.Machine.Service.RevokeMachine(t.Context(), kernel.Principal{Owner: o}, kernel.MachineID(own)); err != nil {
			t.Fatal(err)
		}
		if r := g.do(t, o, http.MethodPut, "/v1/providers/p", map[string]any{"name": "renamed"}).want(t, "rename", http.StatusOK); r.obj["name"] != "renamed" {
			t.Fatalf("rename %s", r.raw)
		}
		r = g.do(t, o, http.MethodPut, "/v1/providers/p", map[string]any{"execution_mode": "server"}).want(t, "back to server", http.StatusOK)
		if r.obj["execution_mode"] != "server" || r.obj["machine_id"] != nil {
			t.Fatalf("back to server %s", r.raw)
		}
	})
}

// A machine channel with no computer chosen (an imported one) is skipped by the
// route, which shows it unavailable as machine_unavailable, and the next
// channel serves; the old channel settings rebind it with the PUT they
// send on saving a chosen computer, which checks the computer is the
// owner's as any rebind does; renaming it alone is not a rebind.
func TestCompatProviderMachineRebind(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o = "alice"
		g.do(t, o, http.MethodPost, "/v1/providers", machineProvider("lan", "")).want(t, "unbound", http.StatusCreated)
		g.do(t, o, http.MethodPost, "/v1/providers", map[string]any{"id": "srv", "name": "srv", "base_url": "https://up.example/v1",
			"supported_formats": []string{"openai"}, "api_key": "sk-s-0000"}).want(t, "server", http.StatusCreated)
		g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "m", "name": "M"}).want(t, "model", http.StatusCreated)
		for _, p := range []string{"lan", "srv"} {
			g.do(t, o, http.MethodPost, "/v1/providers/"+p+"/bindings", map[string]any{"model_id": "m"}).want(t, "bind "+p, http.StatusCreated)
		}
		g.do(t, o, http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": []string{"lan", "srv"}}).want(t, "reorder", http.StatusNoContent)
		hops := g.do(t, o, http.MethodGet, "/v1/models/m/route", nil).obj["hops"].([]any)
		first := hops[0].(map[string]any)
		if len(hops) != 2 || first["provider_id"] != "lan" || first["execution_mode"] != "machine" || first["available"] != false ||
			first["reason"] != "machine_unavailable" || hops[1].(map[string]any)["available"] != true {
			t.Fatalf("route %v", hops)
		}
		if r := g.do(t, o, http.MethodPut, "/v1/providers/lan", map[string]any{"name": "LAN"}).want(t, "rename", http.StatusOK); r.obj["name"] != "LAN" {
			t.Fatalf("rename %s", r.raw)
		}
		bobs := g.machine(t, "bob", "m-bob", false)
		if r := g.do(t, o, http.MethodPut, "/v1/providers/lan", map[string]any{"execution_mode": "machine", "machine_id": bobs}); r.code != http.StatusNotFound {
			t.Fatalf("rebind to bob's = %d %s", r.code, r.raw)
		}
		own := g.machine(t, o, "m-new", false)
		save := map[string]any{"name": "LAN", "execution_mode": "machine", "machine_id": own, "inline_images": false,
			"base_url": "http://192.168.1.20:11434/v1", "supported_formats": []string{"openai"}, "endpoints": map[string]any{}}
		r := g.do(t, o, http.MethodPut, "/v1/providers/lan", save).want(t, "rebind", http.StatusOK)
		if r.obj["machine_id"] != own || r.obj["has_api_key"] != true || len(r.obj["bindings"].([]any)) != 1 {
			t.Fatalf("rebound %s", r.raw)
		}
	})
}

// Old TestProviderHandlerValidateClientExecutionMode, the rows the server can
// reach: only server, client and machine are modes, an empty one is
// server. A client channel is stored with its mode (production has some,
// and the import writes them through this route) and is never routed:
// this server runs no browser executor, so the route shows it unavailable
// and the next channel serves.
func TestCompatProviderExecutionModes(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		for _, tc := range []struct {
			mode, stored string
			code         int
		}{
			{"server", "server", http.StatusCreated},
			{"", "server", http.StatusCreated},
			{"client", "client", http.StatusCreated},
			{"elsewhere", "", http.StatusBadRequest},
		} {
			r := g.do(t, "alice", http.MethodPost, "/v1/providers", map[string]any{"id": "m-" + tc.mode, "name": "n",
				"base_url": "", "supported_formats": []string{"openai"}, "execution_mode": tc.mode, "api_key": "sk-0000"})
			if r.code != tc.code {
				t.Errorf("mode %q = %d %s", tc.mode, r.code, r.raw)
			}
			if tc.code == http.StatusCreated && r.obj["execution_mode"] != tc.stored {
				t.Errorf("mode %q stored as %v", tc.mode, r.obj["execution_mode"])
			}
		}
		if r := g.do(t, "alice", http.MethodGet, "/v1/providers", nil).find("m-client"); r == nil || r["execution_mode"] != "client" {
			t.Fatalf("client channel listed as %v", r)
		}
		g.do(t, "alice", http.MethodPost, "/v1/models", map[string]any{"id": "m", "name": "M"}).want(t, "model", http.StatusCreated)
		for _, p := range []string{"m-client", "m-server"} {
			g.do(t, "alice", http.MethodPost, "/v1/providers/"+p+"/bindings", map[string]any{"model_id": "m"}).want(t, "bind "+p, http.StatusCreated)
		}
		g.do(t, "alice", http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": []string{"m-client", "m-server", "m-"}}).
			want(t, "reorder", http.StatusNoContent)
		r := g.do(t, "alice", http.MethodGet, "/v1/models/m/route", nil)
		hops := r.obj["hops"].([]any)
		first := hops[0].(map[string]any)
		if len(hops) != 2 || first["provider_id"] != "m-client" || first["execution_mode"] != "client" || first["available"] != false ||
			first["reason"] != "client_executor_unavailable" || hops[1].(map[string]any)["available"] != true {
			t.Fatalf("route %s", r.raw)
		}
	})
}
