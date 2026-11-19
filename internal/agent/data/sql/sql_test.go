package sql_test

import (
	"testing"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/agent/contracttest"
	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func TestMigrationParity(t *testing.T) {
	storetest.CheckMigrationParity(t, []store.Migrations{agentsql.Migrations()})
}

func TestContract(t *testing.T) {
	matrix.Run(t, []store.Migrations{agentsql.Migrations()}, func(t *testing.T, db store.DB) {
		s := agentsql.New(db, wallclock.Clock{})
		contracttest.Run(t, contracttest.Ports{
			Tx: db, Presets: s, Promotions: s, Bind: s.Bind, Hints: db.Hints(), HintTopic: actdomain.PrefTopic,
		})
	})
}
