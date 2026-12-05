package domain

// Optional says which optional backends are configured.
type Optional struct {
	WebSearch  bool
	CloudSpace bool
	Memory     bool
}

// Capabilities are the deployment-level facts the frontend reads. They are
// derived once at boot and carry no account switch and no credential.
type Capabilities struct {
	Form          Form
	Identity      string // identity Provider.ID()
	Sandboxes     []SandboxProviderID
	WebSearch     bool
	BlobPublicURL bool // blob signed URLs reachable from the public internet
	CloudSpace    bool
	Memory        bool // the memory service runs, so its sections and readiness are served
}

// DeriveCapabilities is pure; the sandboxes are the plan's.
func DeriveCapabilities(plan DeploymentPlan, opt Optional) Capabilities {
	var sb []SandboxProviderID
	if plan.Sandbox != "" {
		sb = []SandboxProviderID{plan.Sandbox}
	}
	return Capabilities{
		Form:          plan.Form,
		Identity:      string(plan.Identity),
		Sandboxes:     sb,
		WebSearch:     opt.WebSearch,
		BlobPublicURL: plan.Blob == BlobS3 && plan.Cfg.PresignEndpoint != "",
		CloudSpace:    opt.CloudSpace,
		Memory:        opt.Memory,
	}
}
