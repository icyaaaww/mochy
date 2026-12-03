package wire

import (
	"errors"
	"net/http"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// TestSecondImportIsRefusedBeforeItWrites, on both engines: an import into
// a store that an import already filled is refused with
// legacyapp.ErrTargetNotEmpty before its first write. It reports nothing
// written, and a change the owner made to an imported channel survives;
// an import that got as far as the channels would replace it with the old
// row and only then meet the first tree.
func TestSecondImportIsRefusedBeforeItWrites(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("unused"))
		old := legacyTree()
		old.agents = []legacyapp.Agent{{ID: "agent_mine", Name: "Mine", SystemPrompt: "p"}}
		old.channels = legacyapp.Channels{
			Providers: []legacyapp.Provider{{ID: "own", Name: "Own", ExecutionMode: "server", BaseURL: up.URL(), Enabled: true,
				Formats: []string{"openai"}, SealedKey: sealedOld(t, "sk-own-0000")}},
			Catalog:  []byte(`[{"id":"local-model","name":"Local Model"}]`),
			Bindings: []legacyapp.Binding{{Provider: "own", Model: "local-model"}},
		}
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		opt := Options{Deploy: upDeploy(up)}
		first, err := importOld(t, db, plan, opt, old)
		if err != nil {
			t.Fatal(err)
		}
		if !first.Clean() || first.Providers != 1 || first.Agents != 1 || first.Trees != 1 {
			t.Fatalf("first report %+v", first)
		}

		p := newCompatProcPlan(t, db, opt, plan)
		p.start()
		p.call(http.MethodPut, "/api/v1/providers/own", map[string]any{"name": "Renamed"}, http.StatusOK, nil)

		rep, err := importOld(t, db, plan, opt, old)
		if !errors.Is(err, legacyapp.ErrTargetNotEmpty) {
			t.Fatalf("a second import: %v, want %v", err, legacyapp.ErrTargetNotEmpty)
		}
		if rep == nil || len(rep.Accounts) != 0 || rep.Providers != 0 || rep.Agents != 0 || rep.Trees != 0 || len(rep.Problems) != 0 {
			t.Fatalf("a refused import reports %+v", rep)
		}
		var providers []map[string]any
		p.call(http.MethodGet, "/api/v1/providers", nil, http.StatusOK, &providers)
		if len(providers) != 1 || providers[0]["id"] != "own" || providers[0]["name"] != "Renamed" {
			t.Fatalf("providers after a refused import %v, want the one the owner renamed", providers)
		}
	})
}
