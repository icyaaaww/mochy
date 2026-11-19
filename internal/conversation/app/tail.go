package app

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// tailPage is how many entries TailOf reads per range; a tail is almost
// always in the first page.
const tailPage = 16

// TailOf reads b's path backwards, a page at a time, to its last visible
// node. Entries other than nodes (failures, segments) are skipped.
func TailOf(ctx context.Context, r Reads, b kernel.BranchID) (domain.Tail, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.Tail{}, err
	}
	for i := len(v.Path) - 1; i >= 0; i-- {
		pr := v.Path[i]
		for hi := pr.UpTo; hi >= 2; hi -= tailPage {
			lo := max(2, hi-tailPage+1)
			raw, err := r.Branches().ReadRange(ctx, pr.Branch, lo, hi)
			if err != nil {
				return domain.Tail{}, err
			}
			for j := len(raw) - 1; j >= 0; j-- {
				e, err := wire.Upcast(raw[j])
				if err != nil {
					return domain.Tail{}, err
				}
				if n, ok := e.(wire.Node); ok && n.Role != wire.RoleInjection {
					return domain.TailOf(n), nil
				}
			}
		}
	}
	return domain.Tail{Empty: true}, nil
}
