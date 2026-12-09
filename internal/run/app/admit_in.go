package app

import (
	"context"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// AdmitHiddenInput starts an internal hidden root run on a fresh tree (zero
// rows written to activity_entries). Config is the pre-built frozen run
// configuration (with Hidden: true and its trusted Source). Kind defaults to
// domain.KindUser when omitted.
type AdmitHiddenInput struct {
	Key     domain.AdmitKey
	Kind    domain.RunKind
	Message *msg.Message
	Config  domain.ConfigSnapshot
}

// PlanHidden builds the AdmissionPlan for a hidden root run outside any write
// transaction so the caller can commit it inside its own locked transaction
// via AdmitIn.
func (a *Admission) PlanHidden(ctx context.Context, p kernel.Principal, in AdmitHiddenInput) (AdmissionPlan, error) {
	if in.Key == "" || len(in.Config.Body) == 0 {
		return AdmissionPlan{}, fmt.Errorf("%w: hidden admission requires key and config", domain.ErrInvalidRun)
	}
	kind := in.Kind
	if kind == "" {
		kind = domain.KindUser
	}
	cfg := in.Config
	adm := admission{
		owner:   p.Owner,
		target:  domain.NewTree(),
		kind:    kind,
		key:     in.Key,
		message: in.Message,
		config:  &cfg,
	}
	hash, sentHash, err := requestHashes(adm)
	if err != nil {
		return AdmissionPlan{}, err
	}
	built, err := a.buildAdmissionPlan(ctx, adm, hash, sentHash)
	if err != nil {
		return AdmissionPlan{}, err
	}
	if built.replay != nil {
		return AdmissionPlan{}, fmt.Errorf("%w: %s", ErrAdmitKeyTaken, in.Key)
	}
	return built.plan, nil
}

// AdmitIn commits plan inside the caller's existing store.Tx, folding its
// activity Listing via Stores.inListing (which flushes once at the end of the
// call). If the caller later returns an error from its transaction, the entire
// admission (tree, branch, run.attempt work item, and root execution) rolls
// back atomically.
func (a *Admission) AdmitIn(ctx context.Context, tx store.Tx, p kernel.Principal, plan AdmissionPlan) (AdmitOutput, error) {
	if plan.Owner != p.Owner {
		return AdmitOutput{}, fmt.Errorf("%w: plan owner mismatch", domain.ErrForbidden)
	}
	var c AdmitCommitted
	if err := a.stores.inListing(ctx, tx, func(l *actapp.Listing) error {
		var err error
		c, err = a.stores.admitIn(ctx, l, plan)
		return err
	}); err != nil {
		return AdmitOutput{}, err
	}
	if c.Queued {
		return receipt(plan, c), nil
	}
	if plan.Run == nil {
		return AdmitOutput{Tree: plan.Tree, Branch: plan.Branch}, nil
	}
	return AdmitOutput{Run: plan.Run.ID, Exec: plan.Run.Exec(), Tree: plan.Run.Tree, Branch: plan.Run.Branch}, nil
}
