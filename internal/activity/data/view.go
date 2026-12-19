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
		snap = domain.Snapshot{Trees: views(rows, nil)}
		return err
	})
	return snap, err
}

func queryTreeIDs(q query.Q, sql string, args ...any) ([]kernel.TreeID, error) {
	rows, err := q.Query(sql, args...)
	if err != nil {
		return nil, fmt.Errorf("activity: page trees: %w", err)
	}
	defer rows.Close()
	var out []kernel.TreeID
	for rows.Next() {
		var tree string
		if err := rows.Scan(&tree); err != nil {
			return nil, err
		}
		out = append(out, kernel.TreeID(tree))
	}
	return out, rows.Err()
}

// Page reads up to limit trees of the owner in keyset order
// (any_branch_pinned DESC, max_last_activity_at DESC, tree DESC), optionally
// strictly after cursor, returning each tree's full listed entries and
// NextCursor in one read snapshot. The SQL order is domain.TreeKey's, so the
// next cursor is the last tree's key.
func (s *Store) Page(ctx context.Context, o kernel.OwnerID, after *domain.TreeCursor, limit int) (snap domain.Snapshot, err error) {
	if limit <= 0 {
		return domain.Snapshot{}, nil
	}
	stamp := timeKeyExpr(s.db.Engine(), "e.body")
	pinned := entryPinnedExpr(s.db.Engine())
	// Clients compare sort_key bytes, so tied times order tree ids by bytes
	// too, whatever collation the PG database defaults to.
	tree := query.Pick(s.db.Engine(), `t.tree COLLATE "C"`, "t.tree")
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		snap = domain.Snapshot{}
		q := query.Of(rh)
		sql := `SELECT t.tree FROM (
			SELECT e.tree AS tree,
				MAX(CASE WHEN ` + pinned + ` THEN 1 ELSE 0 END) AS pinned,
				MAX(` + stamp + `) AS ts
			FROM activity_entries e
			WHERE e.owner = ? AND e.listed
			GROUP BY e.tree
		) t`
		args := []any{string(o)}
		if after != nil {
			var pinArg int64
			if after.Pinned {
				pinArg = 1
			}
			sql += ` WHERE (t.pinned, t.ts, ` + tree + `) < (?, ?, ?)`
			args = append(args, pinArg, domain.TimeKey(after.LastActivityAt), string(after.Tree))
		}
		sql += ` ORDER BY t.pinned DESC, t.ts DESC, ` + tree + ` DESC LIMIT ?`
		args = append(args, int64(limit+1))

		ids, err := queryTreeIDs(q, sql, args...)
		if err != nil {
			return err
		}
		hasMore := len(ids) > limit
		if hasMore {
			ids = ids[:limit]
		}
		if len(ids) == 0 {
			return nil
		}
		rows, err := queryEntries(q, entrySelect+` WHERE e.owner = ? AND e.listed AND e.tree IN (`+marks(len(ids))+`) ORDER BY e.tree, e.branch`,
			append([]any{string(o)}, treeArgs(ids)...)...)
		if err != nil {
			return err
		}
		snap = domain.Snapshot{Trees: viewsOrdered(rows, ids)}
		if hasMore && len(snap.Trees) > 0 {
			next := domain.TreeKey(snap.Trees[len(snap.Trees)-1])
			snap.NextCursor = &next
		}
		return nil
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

// viewsOrdered groups listed rows per tree in list order, preserving order of ids.
func viewsOrdered(rows []viewRow, ids []kernel.TreeID) []domain.TreeView {
	by := make(map[kernel.TreeID]*domain.TreeView, len(ids))
	for _, r := range rows {
		v, ok := by[r.entry.Tree]
		if !ok {
			v = &domain.TreeView{Tree: r.entry.Tree, Version: r.version}
			by[r.entry.Tree] = v
		}
		v.Items = append(v.Items, domain.NewListItem(r.entry, r.receipt))
	}
	out := make([]domain.TreeView, 0, len(ids))
	for _, id := range ids {
		if v, ok := by[id]; ok {
			slices.SortFunc(v.Items, domain.CompareItems)
			out = append(out, *v)
		}
	}
	return out
}

// timeKeyExpr is domain.TimeKey in SQL, over the last_activity_at the body
// column stores (UTC RFC 3339, trailing fraction zeros trimmed): the seconds,
// then the fraction padded to nine digits. Only the JSON accessor differs per
// engine.
func timeKeyExpr(engine store.Engine, body string) string {
	at := query.Pick(engine, "("+body+"::jsonb ->> 'last_activity_at')", "("+body+" ->> 'last_activity_at')")
	return "(substr(" + at + ",1,19) || substr(replace(substr(" + at + ",21),'Z','') || '000000000',1,9))"
}

func entryPinnedExpr(engine store.Engine) string {
	return query.Pick(engine, "(e.body::jsonb ->> 'pinned') = 'true'", "(e.body ->> 'pinned') = 1")
}

func entryLineTitleExpr(engine store.Engine) string {
	return query.Pick(engine, "COALESCE(e.body::jsonb ->> 'line_title', '')", "COALESCE(e.body ->> 'line_title', '')")
}

func entryPrevTitlesMatchExpr(engine store.Engine) string {
	return query.Pick(engine,
		`EXISTS (SELECT 1 FROM jsonb_array_elements_text(COALESCE(e.body::jsonb -> 'previous_titles', '[]'::jsonb)) AS pt(v) WHERE pt.v ILIKE ? ESCAPE '\')`,
		`EXISTS (SELECT 1 FROM json_each(COALESCE(json_extract(e.body, '$.previous_titles'), '[]')) WHERE CAST(value AS TEXT) LIKE ? ESCAPE '\')`,
	)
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

// Search matches listed rows whose title, line_title, previous_titles or
// preview contains q, ignoring case (ILIKE on PG; SQLite's LIKE folds ASCII
// only), ordered by list order (pinned DESC, last_activity_at DESC, branch ASC).
func (s *Store) Search(ctx context.Context, o kernel.OwnerID, q string, limit int) (out []domain.ListItem, err error) {
	if limit <= 0 {
		return nil, nil
	}
	like := query.Pick(s.db.Engine(), "ILIKE", "LIKE")
	stamp := timeKeyExpr(s.db.Engine(), "e.body")
	pinned := entryPinnedExpr(s.db.Engine())
	lineTitle := entryLineTitleExpr(s.db.Engine())
	prevMatch := entryPrevTitlesMatchExpr(s.db.Engine())
	pattern := "%" + likeEscaper.Replace(q) + "%"
	err = s.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		out = nil
		rq := query.Of(rh)

		rows, err := queryEntries(rq, entrySelect+` WHERE e.owner = ? AND e.listed AND (e.title `+like+` ? ESCAPE '\' OR e.preview `+like+` ? ESCAPE '\' OR `+lineTitle+` `+like+` ? ESCAPE '\' OR `+prevMatch+`)
			ORDER BY CASE WHEN `+pinned+` THEN 1 ELSE 0 END DESC, `+stamp+` DESC, e.branch ASC LIMIT ?`,
			string(o), pattern, pattern, pattern, pattern, int64(limit))
		for _, r := range rows {
			out = append(out, domain.NewListItem(r.entry, r.receipt))
		}
		return err
	})
	return out, err
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
