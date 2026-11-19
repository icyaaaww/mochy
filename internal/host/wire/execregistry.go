package wire

import (
	"fmt"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
)

// newExecRegistry holds machine under envapp.MachineProvider and the
// plan's sandbox provider, built by cat.Exec from the plan's config.
func newExecRegistry(machine execenv.Provisioner, cat app.ProviderCatalog, plan hostdomain.DeploymentPlan) (execenv.Registry, error) {
	r := execenv.Registry{envapp.MachineProvider: machine}
	if plan.Sandbox == "" {
		return r, nil
	}
	id := string(plan.Sandbox)
	if id == envapp.MachineProvider {
		return nil, fmt.Errorf("wire: sandbox provider %q collides", id)
	}
	p, err := cat.Exec[plan.Sandbox](plan.Cfg)
	if err != nil {
		return nil, fmt.Errorf("wire: sandbox provider %q: %w", id, err)
	}
	r[id] = p
	return r, nil
}
