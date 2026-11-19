package httpapi

import (
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
)

// The response bodies. Lists are never null.
type (
	itemView struct {
		ID       domain.ItemID   `json:"id"`
		Branch   string          `json:"branch"`
		Kind     domain.ItemKind `json:"kind"`
		Mode     domain.Mode     `json:"mode"`
		Content  domain.Content  `json:"content"`
		Seq      domain.Seq      `json:"seq"`
		QueuedAt time.Time       `json:"queued_at"`
	}
	queueBody struct {
		Items []itemView `json:"items"`
	}
)

func queueView(items []domain.Item) queueBody {
	out := queueBody{Items: make([]itemView, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, itemView{ID: it.ID(), Branch: string(it.Branch()), Kind: it.Kind(),
			Mode: it.Mode(), Content: it.Content(), Seq: it.Seq(), QueuedAt: it.QueuedAt()})
	}
	return out
}
