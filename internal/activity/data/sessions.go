package data

import (
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// SessionEntries uses the same normalized UTC key as the history index.
func (s *Store) SessionEntries(sn store.Snapshot, p app.SessionPage) ([]app.SessionEntry, error) {
	stamp := query.Pick(s.db.Engine(), pgSessionTime, sqliteSessionTime)
	pin := query.Pick(s.db.Engine(), "(body::jsonb ->> 'pinned') = 'true'", "(body ->> 'pinned') = 1")
	sql := query.Pick(s.db.Engine(), pgSessionSelect, sqliteSessionSelect) + " WHERE e.owner = ?"
	args := []any{string(p.Owner)}
	order := stamp + " DESC, e.branch DESC"
	switch {
	case p.Branch != "":
		sql += " AND e.branch = ?"
		args = append(args, string(p.Branch))
	case p.Tree != "":
		sql += " AND e.tree = ?"
		args = append(args, string(p.Tree))
	case p.Pins:
		sql += " AND " + pin
		group := query.Pick(s.db.Engine(), "(body::jsonb ->> 'group')", "(body ->> 'group')")
		primary := query.Pick(s.db.Engine(), "(body::jsonb ->> 'primary') = 'true'", "(body ->> 'primary') = 1")
		outer := func(expr string) string { return strings.ReplaceAll(expr, "body", "e.body") }
		order = "CASE WHEN " + outer(primary) + " THEN (SELECT MAX(" + stamp + ") FROM activity_entries member WHERE member.tree=e.tree AND " + group + "=" + outer(group) + " AND (NOT COALESCE(" + pin + ",false) OR " + primary + ")) ELSE " + outer(stamp) + " END DESC, e.branch"

	case p.Recent:
		sql += " AND NOT COALESCE(" + pin + ",false)"
		if len(p.Live) > 0 {
			op := " NOT IN "
			if p.OnlyLive {
				op = " IN "
			}
			sql += " AND e.branch" + op + "(" + marks(len(p.Live)) + ")"
			for _, b := range p.Live {
				args = append(args, string(b))
			}
		}
	default:
		if p.ExcludeDelegated {
			origin := query.Pick(s.db.Engine(), "COALESCE(e.body::jsonb ->> 'origin','')", "COALESCE(e.body ->> 'origin','')")
			sql += " AND " + origin + " != ?"
			args = append(args, string(domain.OriginDelegation))
		}
		if p.AfterID != "" {
			key := p.Before.UTC().Format("2006-01-02T15:04:05.000000000")
			key = key[:19] + key[20:]
			sql += " AND " + stamp + " <= ? AND (" + stamp + ",e.branch) < (?,?)"
			args = append(args, key, key, string(p.AfterID))
		}
	}
	sql += " ORDER BY " + order
	if p.Limit > 0 {
		sql += " LIMIT ?"
		args = append(args, int64(p.Limit))
	}
	rows, err := query.Of(sn).Query(sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.SessionEntry
	for rows.Next() {
		var e app.SessionEntry
		var title domain.Entry
		var stamp string
		if err := rows.Scan(&e.Branch, &e.Tree, &title.Title, &title.LineTitle, &e.Preview, &stamp, &e.Parent, &e.LatestRun, &e.Pending, &e.Waiting, &e.Pinned); err != nil {
			return nil, err
		}
		e.Title = domain.DisplayTitle(title)
		e.LastActivityAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Project only values the tool can display. The body also contains historical
// turn marks and responders, which grow for the lifetime of the branch.
const pgSessionSelect = `SELECT e.branch, e.tree, e.title, COALESCE(b.line_title,''), COALESCE(b.preview_text,''),
 b.last_activity_at, COALESCE(b.spawn->>'parent_branch',b.parent,''), COALESCE(b.runs->-1->>'run',''),
 COALESCE(jsonb_array_length(b.inputs),0), COALESCE(jsonb_array_length(b.questions),0)>0, COALESCE(b.pinned,false)
 FROM activity_entries e CROSS JOIN LATERAL jsonb_to_record(e.body::jsonb) AS b(
 line_title text, preview_text text, last_activity_at text, parent text, spawn jsonb, runs jsonb,
 inputs jsonb, questions jsonb, pinned boolean)`

const sqliteSessionSelect = `SELECT e.branch, e.tree, e.title, COALESCE(e.body->>'line_title',''), COALESCE(e.body->>'preview_text',''),
 e.body->>'last_activity_at', COALESCE(json_extract(e.body,'$.spawn.parent_branch'),e.body->>'parent',''),
 COALESCE(json_extract(e.body,'$.runs[#-1].run'),''), COALESCE(json_array_length(e.body,'$.inputs'),0),
 COALESCE(json_array_length(e.body,'$.questions'),0)>0, COALESCE(e.body->>'pinned',0)
 FROM activity_entries e`

const pgSessionTime = `(substr((body::jsonb ->> 'last_activity_at'),1,19) || substr(replace(substr((body::jsonb ->> 'last_activity_at'),21),'Z','') || '000000000',1,9))`

const sqliteSessionTime = `(substr((body ->> 'last_activity_at'),1,19) || substr(replace(substr((body ->> 'last_activity_at'),21),'Z','') || '000000000',1,9))`
