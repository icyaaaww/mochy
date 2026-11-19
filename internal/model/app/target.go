package app

import (
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// targetOf maps a channel location to an egress target.
func targetOf(l domain.Location, owner kernel.OwnerID, caller *kernel.LeaseRef) egress.Target {
	return egress.Target{Location: l.Kind, Owner: owner, Machine: l.Machine, Caller: caller}
}

// sendFrom is the location a target sends from, in domain terms.
func sendFrom(t egress.Target) domain.Location {
	return domain.Location{Kind: t.Location, Machine: t.Machine}
}
