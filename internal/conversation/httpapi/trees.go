package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

type refJSON struct {
	Branch kernel.BranchID `json:"branch"`
	Seq    kernel.Seq      `json:"seq"`
}

func refOf(r domain.NodeRef) refJSON { return refJSON{Branch: r.Branch, Seq: r.Seq} }

type branchJSON struct {
	ID        kernel.BranchID   `json:"id"`
	Parent    kernel.BranchID   `json:"parent,omitempty"`
	ForkAt    *refJSON          `json:"fork_at,omitempty"`
	Kind      domain.BranchKind `json:"kind"`
	Head      kernel.Seq        `json:"head"`
	Leaf      kernel.NodeID     `json:"leaf,omitempty"`
	Deleted   bool              `json:"deleted,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
}

type treeMapJSON struct {
	Tree     kernel.TreeID     `json:"tree"`
	Root     kernel.BranchID   `json:"root"`
	Branches []branchJSON      `json:"branches"`
	Leaves   []kernel.BranchID `json:"leaves"`
}

// treeMap serves GET /trees/{id}/map: every branch, deleted ones kept as
// the tombstones their children hang from, sorted by id.
func (h *handler) treeMap(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	tree, err := kernel.ParseID[kernel.TreeID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var m domain.TreeMap
	err = h.reads.View(r.Context(), func(ctx context.Context, rd app.Reads) (err error) {
		m, err = app.NewGetTreeMap(rd.Trees(), rd.Branches()).Do(ctx, o, tree)
		return err
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if err := h.requireVisibleTree(r.Context(), o, tree); err != nil {
		h.writeError(w, r, err)
		return
	}
	out := treeMapJSON{Tree: m.Tree, Root: m.Root, Branches: []branchJSON{}, Leaves: m.Leaves()}
	for _, row := range m.Rows {
		b := branchJSON{ID: row.Branch, Parent: row.Parent, Kind: row.Kind, Head: row.Head,
			Leaf: row.Leaf, Deleted: row.Deleted, CreatedAt: row.CreatedAt}
		if row.Parent != "" {
			at := refOf(row.ForkAt)
			b.ForkAt = &at
		}
		out.Branches = append(out.Branches, b)
	}
	slices.SortFunc(out.Branches, func(a, b branchJSON) int { return cmp.Compare(a.ID, b.ID) })
	if out.Leaves == nil {
		out.Leaves = []kernel.BranchID{}
	}
	writeJSON(w, http.StatusOK, out)
}
