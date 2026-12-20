package wire

import (
	"fmt"
	"log/slog"
	"net/http"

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
	// Sessions verifies and checks liveness of deployment sessions (non-nil on OIDC).
	Sessions *identityapp.Sessions
	// Account serves the old frontend's account routes; nil when the
	// provider has no interactive login (local).
	Account identity.AccountRoutes
	// TimeZone serves the user's time zone in every form.
	TimeZone http.Handler
}

// identity constructs the plan's identity provider over db's sessions and
// login states, with the user's profiles.
func (a *Assembler) identity(plan hostdomain.DeploymentPlan, db store.DB, profiles *identityapp.Profiles, clk kernel.Clock) (identityStack, error) {
	mk, ok := a.cat.Identity[plan.Identity]
	if !ok {
		return identityStack{}, fmt.Errorf("%w: identity %s", app.ErrProviderNotLinked, plan.Identity)
	}
	accounts := identitydata.NewAccounts(db)
	sessions := identityapp.NewSessions(accounts, identitydata.NewSessions(db), profiles, clk, slog.Default())
	idp, err := mk(plan.Cfg, identity.BuiltinDeps{Sessions: sessions, LoginStates: identitydata.NewLoginStates(db)})
	if err != nil {
		return identityStack{}, err
	}
	st := identityStack{IdentityProvider: idp, Sessions: sessions, TimeZone: identityhttp.TimeZone(profiles)}
	if idp.Provider.Routes() != nil {
		st.Account = identityhttp.New(profiles)
	}
	return st, nil
}
