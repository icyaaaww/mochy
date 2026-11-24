package app

import (
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// rowOf is the side row r is admitted with.
func rowOf(r domain.Record) execapp.RunRow {
	return execapp.RunRow{ID: r.Exec(), Owner: r.Owner, Tree: r.Tree, Branch: r.Branch, AdmitKey: string(r.AdmitKey),
		RequestHash: r.RequestHash, SentHash: r.SentHash, Kind: string(r.Kind), Mode: string(r.Config.Mode), ConfigBody: r.Config.Body,
		ConfigHash: r.Config.Hash, FgWindow: r.Config.FgWindow,
		RootBranch: r.Lineage.RootBranch, WokenFor: r.WokenFor, AdmittedAt: r.AdmittedAt}
}

// recordOf is the run of row; its lineage, state and outcome are its root
// execution's.
func recordOf(row *execapp.RunRow) domain.Record {
	r := domain.Record{ID: kernel.RunOf(row.ID), Owner: row.Owner, Tree: row.Tree, Branch: row.Branch,
		Kind: domain.RunKind(row.Kind), AdmitKey: domain.AdmitKey(row.AdmitKey), RequestHash: row.RequestHash, SentHash: row.SentHash,
		AdmittedAt: row.AdmittedAt, WokenFor: row.WokenFor, State: row.State, Outcome: row.Outcome,
		ForegroundSince: row.ForegroundSince,
		Config: domain.ConfigSnapshot{Body: row.ConfigBody, Hash: row.ConfigHash,
			Mode: agentdomain.Mode(row.Mode), FgWindow: row.FgWindow},
		Lineage: domain.Lineage{Root: kernel.RunOf(row.Root), RootBranch: row.RootBranch}}
	if row.Parent != "" {
		p := kernel.RunOf(row.Parent)
		r.Lineage.Parent = &p
	}
	return r
}

// optRecord is recordOf of a lookup that may have found nothing.
func optRecord(row *execapp.RunRow, err error) (*domain.Record, error) {
	if err != nil || row == nil {
		return nil, err
	}
	r := recordOf(row)
	return &r, nil
}
