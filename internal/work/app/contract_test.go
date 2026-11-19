package app_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/worktest"
)

// TestFakeItemsContract: the fake the app tests run on keeps the Items
// contract the store keeps.
func TestFakeItemsContract(t *testing.T) {
	worktest.Run(t, func(_ *testing.T, env worktest.Env) worktest.Subject {
		return app.NewFakeSubject(env.Kinds, env.Clock)
	})
}
