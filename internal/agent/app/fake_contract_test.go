package app_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/contracttest"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// TestFakeStoreContract holds the fake behind every use case's tests to the
// contract the SQL store keeps (CAS, uniqueness, rollback, nested Tx), so a
// use case cannot pass on a rule the real store does not have. The fake has
// no hint bus; the SQL suite holds the Hints.
func TestFakeStoreContract(t *testing.T) {
	presets, promotions, tx, bind := app.FakeStore()
	contracttest.Run(t, contracttest.Ports{
		Tx: tx, Presets: presets, Promotions: promotions, Bind: bind,
		NotApplicable: contract.NotApplicable{"Hints": "the fake has no hint bus; the SQL suite holds the Hints"},
	})
}
