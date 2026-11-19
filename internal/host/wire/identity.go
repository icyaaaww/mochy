package wire

import (
	"fmt"
	"log/slog"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity"
	identityapp "github.com/mochyai/mochy/internal/identity/app"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	identityhttp "github.com/mochyai/mochy/internal/identity/httpapi"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// identityStack is the plan's provider and the deployment's own sessions
// and profiles it logs in to.
type identityStack struct {
	app.IdentityProvider
	// Account serves the old frontend's account routes; nil when the
	// provider has no interactive login (local).
	Account identity.AccountRoutes
}

// identity constructs the plan's identity provider over db's sessions and
// login states, with the profiles kept in the owner's files.
func (a *Assembler) identity(plan hostdomain.DeploymentPlan, db store.DB, space *filesapp.Space, clk kernel.Clock) (identityStack, error) {
	mk, ok := a.cat.Identity[plan.Identity]
	if !ok {
		return identityStack{}, fmt.Errorf("%w: identity %s", app.ErrProviderNotLinked, plan.Identity)
	}
	accounts := identitydata.NewAccounts(db)
	profiles := identityapp.NewProfiles(accounts, identitydata.Avatars{Space: space}, slog.Default())
	sessions := identityapp.NewSessions(accounts, identitydata.NewSessions(db), profiles, clk, slog.Default())
	idp, err := mk(plan.Cfg, identity.BuiltinDeps{Sessions: sessions, LoginStates: identitydata.NewLoginStates(db)})
	if err != nil {
		return identityStack{}, err
	}
	st := identityStack{IdentityProvider: idp}
	if idp.Provider.Routes() != nil {
		st.Account = identityhttp.New(profiles)
	}
	return st, nil
}
