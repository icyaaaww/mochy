package app

import (
	"context"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/inbox/domain"
)

// Listed is the FactSink of a writer Tx: inbox's facts become the Tx's
// list changes. Nothing else reads the facts (D-r1-1).
type Listed struct {
	List *actapp.Listing
}

func (s Listed) Publish(_ context.Context, f Fact) error {
	s.List.Add(ListFacts(f)...)
	return nil
}

// ListFacts is f in activity's terms (D-act-11): only user turns keep a
// branch listed and a claim settles them; a question routes to its root
// run's branch (D-act-7). Its end is listed by ConcludeIn.
func ListFacts(f Fact) []actdomain.Fact {
	switch v := f.(type) {
	case ItemQueuedV1:
		if v.Kind != domain.Turn {
			return nil
		}
		return []actdomain.Fact{actdomain.InboxPending{Branch: v.Branch, Item: actdomain.InputID(v.Item)}}
	case ItemWithdrawnV1:
		return []actdomain.Fact{actdomain.InboxSettled{Branch: v.Branch, Item: actdomain.InputID(v.Item)}}
	case ItemsClaimedV1:
		out := make([]actdomain.Fact, len(v.Items))
		for i, it := range v.Items {
			out[i] = actdomain.InboxSettled{Branch: v.Branch, Item: actdomain.InputID(it), Run: v.Run}
		}
		return out
	case QuestionAskedV1:
		return []actdomain.Fact{actdomain.QuestionAsked{Question: actdomain.QuestionID(v.Question), RootRun: v.RootRun,
			RootBranch: v.RootBranch}}
	}
	return nil
}
