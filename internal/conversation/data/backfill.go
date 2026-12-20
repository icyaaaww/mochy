package data

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// ScanNodesAfter reads up to limit committed conversation nodes ordered by
// node id strictly greater than cursor, decoding each node's parts from
// conv_log. It returns the decoded nodes, the next cursor, and the raw number
// of conv_nodes rows scanned so callers judge EOF by raw scanned rows rather
// than filtered node count.
func (s *Store) ScanNodesAfter(ctx context.Context, cursor string, limit int) ([]app.BackfillNode, string, int, error) {
	if limit <= 0 {
		limit = 200
	}
	type rowRef struct {
		owner  kernel.OwnerID
		tree   kernel.TreeID
		branch kernel.BranchID
		nodeID kernel.NodeID
		seq    kernel.Seq
	}
	var refs []rowRef
	var out []app.BackfillNode
	err := s.db.Read(ctx, func(ctx context.Context, h store.Snapshot) error {
		refs = nil
		out = nil
		q := query.Of(h)
		rows, err := q.Query(`SELECT t.owner, b.tree, n.branch, n.id, n.seq
			FROM conv_nodes n
			JOIN conv_branches b ON b.id = n.branch
			JOIN conv_trees t ON t.id = b.tree
			WHERE n.id > ? AND b.deleted_at IS NULL AND t.deleted_at IS NULL
			ORDER BY n.id ASC LIMIT ?`, cursor, limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r rowRef
			if err := rows.Scan(&r.owner, &r.tree, &r.branch, &r.nodeID, &r.seq); err != nil {
				rows.Close()
				return err
			}
			refs = append(refs, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range refs {
			var kind string
			var ver int
			var body []byte
			var created time.Time
			if err := q.QueryRow(`SELECT type, ver, data, at FROM `+logTable+` WHERE key = ? AND seq = ?`,
				r.branch, r.seq).Scan(&kind, &ver, &body, &created); err != nil {
				return err
			}
			entry, err := wire.Upcast(wire.RawEntry{Type: wire.EntryType{Kind: kind, Version: ver}, Body: body})
			if err != nil {
				return err
			}
			node, ok := entry.(wire.Node)
			if !ok {
				continue
			}
			out = append(out, app.BackfillNode{
				Owner:     r.owner,
				TreeID:    r.tree,
				BranchID:  r.branch,
				NodeID:    r.nodeID,
				CreatedAt: created,
				Parts:     node.Parts,
			})
		}
		return nil
	})
	if err != nil {
		return nil, "", 0, err
	}
	var next string
	if len(refs) > 0 {
		next = string(refs[len(refs)-1].nodeID)
	}
	return out, next, len(refs), nil
}
