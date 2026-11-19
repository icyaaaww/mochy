package data

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

func queryEntries(q query.Q, sql string, args ...any) ([]viewRow, error) {
	rows, err := q.Query(sql, args...)
	if err != nil {
		return nil, fmt.Errorf("activity: entries: %w", err)
	}
	defer rows.Close()
	var out []viewRow
	for rows.Next() {
		var c entryCols
		if err := rows.Scan(c.dest()...); err != nil {
			return nil, err
		}
		r, err := c.row()
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// All reads every listed row of the owner with its tree's version, in one
// snapshot.
func (s *Store) All(ctx context.Context, o kernel.OwnerID) (snap domain.Snapshot, err error) {
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		rows, err := queryEntries(q, entrySelect+` WHERE e.owner = ? AND e.listed ORDER BY e.tree, e.branch`, string(o))
		snap.Trees = views(rows, nil)
		return err
	})
	return snap, err
}

// Trees reads the named trees of the owner that still have a version row,
// each whole, in one snapshot.
func (s *Store) Trees(ctx context.Context, o kernel.OwnerID, ts []kernel.TreeID) (out []domain.TreeView, err error) {
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		stamps, err := queryStamps(q, `SELECT tree, version FROM activity_trees WHERE owner = ? AND tree IN (`+marks(len(ts))+`)`,
			append([]any{string(o)}, treeArgs(ts)...)...)
		if err != nil || len(stamps) == 0 {
			return err
		}
		rows, err := queryEntries(q, entrySelect+` WHERE e.owner = ? AND e.listed AND e.tree IN (`+marks(len(ts))+`)
			ORDER BY e.tree, e.branch`, append([]any{string(o)}, treeArgs(ts)...)...)
		out = views(rows, stamps)
		return err
	})
	return out, err
}

func (s *Store) Stamps(ctx context.Context, o kernel.OwnerID) (out []domain.TreeStamp, err error) {
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		out, err = queryStamps(q, `SELECT tree, version FROM activity_trees WHERE owner = ? ORDER BY tree`, string(o))
		return err
	})
	return out, err
}

// views groups listed rows per tree in list order. With stamps, every
// stamped tree is a view, listed rows or not, at the stamp's version;
// without, the trees with a listed row at the version read with them.
func views(rows []viewRow, stamps []domain.TreeStamp) []domain.TreeView {
	by := map[kernel.TreeID]*domain.TreeView{}
	for _, st := range stamps {
		by[st.Tree] = &domain.TreeView{Tree: st.Tree, Version: st.Version, Items: []domain.ListItem{}}
	}
	for _, r := range rows {
		v, ok := by[r.entry.Tree]
		if !ok && stamps != nil {
			continue
		}
		if !ok {
			v = &domain.TreeView{Tree: r.entry.Tree, Version: r.version}
			by[r.entry.Tree] = v
		}
		v.Items = append(v.Items, domain.NewListItem(r.entry, r.receipt))
	}
	out := make([]domain.TreeView, 0, len(by))
	for _, v := range by {
		slices.SortFunc(v.Items, domain.CompareItems)
		out = append(out, *v)
	}
	domain.SortTrees(out)
	return out
}

func queryStamps(q query.Q, sql string, args ...any) ([]domain.TreeStamp, error) {
	rows, err := q.Query(sql, args...)
	if err != nil {
		return nil, fmt.Errorf("activity: tree versions: %w", err)
	}
	defer rows.Close()
	var out []domain.TreeStamp
	for rows.Next() {
		var (
			t string
			v int64
		)
		if err := rows.Scan(&t, &v); err != nil {
			return nil, err
		}
		out = append(out, domain.TreeStamp{Tree: kernel.TreeID(t), Version: kernel.Seq(v)})
	}
	return out, rows.Err()
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

func treeArgs(ts []kernel.TreeID) []any {
	out := make([]any, len(ts))
	for i, t := range ts {
		out[i] = string(t)
	}
	return out
}

// Search matches listed rows whose title or preview contains q, ignoring
// case (ILIKE on PG; SQLite's LIKE folds ASCII only).
func (s *Store) Search(ctx context.Context, o kernel.OwnerID, q string, limit int) (out []domain.ListItem, err error) {
	like := query.Pick(s.db.Engine(), "ILIKE", "LIKE")
	pattern := "%" + likeEscaper.Replace(q) + "%"
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		rq := query.Of(rh)

		rows, err := queryEntries(rq, entrySelect+` WHERE e.owner = ? AND e.listed AND (e.title `+like+` ? ESCAPE '\' OR e.preview `+like+` ? ESCAPE '\')
			ORDER BY e.branch LIMIT ?`, string(o), pattern, pattern, int64(limit))
		for _, r := range rows {
			out = append(out, domain.NewListItem(r.entry, r.receipt))
		}
		return err
	})
	return out, err
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
