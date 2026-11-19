package data

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/legacy/app"
	"github.com/mochyai/mochy/internal/legacy/domain"
)

// Trees reads the user's live trees: a deleted tree has no session left,
// the old delete removed its rows.
func (v *V0) Trees(ctx context.Context, user string) ([]app.Tree, error) {
	where := "session_trees.user_id = ?"
	args := []any{user}
	if user == "" {
		where = "(session_trees.user_id = '' OR session_trees.user_id = ?)"
		args = []any{domain.AnonymousUser}
	}
	if v.cols["session_trees.deleted_at"] {
		where += " AND session_trees.deleted_at IS NULL"
	}
	var trees []app.Tree
	byID := map[string]int{}
	err := v.rows(ctx, func(scan func(...any) error) error {
		var t app.Tree
		if err := scan(&t.ID, &t.Title, &t.Pinned, &t.CreatedAt); err != nil {
			return err
		}
		t.SessionPins = v.cols["sessions.pinned"]
		byID[t.ID] = len(trees)
		trees = append(trees, t)
		return nil
	}, `SELECT session_trees.id, COALESCE(session_trees.title, ''), `+v.col("session_trees", "pinned", "false")+
		`, session_trees.created_at FROM session_trees WHERE `+where+` ORDER BY session_trees.created_at, session_trees.id`, args...)
	if err != nil || len(trees) == 0 {
		return trees, err
	}
	err = v.rows(ctx, func(scan func(...any) error) error {
		var tree string
		var s app.Session
		var memCtx *string
		if err := scan(&tree, &s.ID, &s.ParentMessageID, &s.Pinned, &s.CreatedAt, &s.MemorySource, &s.MemoryMode, &memCtx,
			&s.Origin, &s.ParentTree, &s.ParentSession, &s.RootTree, &s.SpawnDepth, &s.SpawnToolCall, &s.SpawnAgent,
			&s.SpawnAgentName, &s.Task); err != nil {
			return err
		}
		s.HasMemory = v.cols["sessions.memory_source_id"]
		// A JSON null was an unfixed context, as the old backfill read it.
		if memCtx != nil && *memCtx != "null" {
			raw := json.RawMessage(*memCtx)
			s.MemoryContext = &raw
		}
		i, ok := byID[tree]
		if !ok {
			return fmt.Errorf("legacy: session %s of unknown tree %s", s.ID, tree)
		}
		trees[i].Sessions = append(trees[i].Sessions, s)
		return nil
	}, `SELECT sessions.tree_id, sessions.id, `+v.colNull("sessions", "parent_message_id")+`, `+v.col("sessions", "pinned", "false")+
		`, sessions.created_at, `+v.col("sessions", "memory_source_id", "''")+`, `+v.col("sessions", "memory_mode", "'enabled'")+
		`, `+v.colNullText("sessions", "memory_context")+`, `+v.col("sessions", "origin_kind", "'user'")+
		`, `+v.col("sessions", "parent_tree_id", "''")+`, `+v.col("sessions", "parent_session_id", "''")+
		`, `+v.col("sessions", "root_tree_id", "''")+`, `+v.col("sessions", "spawn_depth", "0")+
		`, `+v.col("sessions", "spawned_by_tool_call_id", "''")+`, `+v.col("sessions", "spawned_by_agent_id", "''")+
		`, `+v.col("sessions", "spawned_by_agent_name", "''")+`, `+v.col("sessions", "spawn_task", "''")+
		` FROM sessions JOIN session_trees ON session_trees.id = sessions.tree_id WHERE `+where+
		` ORDER BY sessions.created_at, sessions.id`, args...)
	return trees, err
}

// colNull is a nullable column, NULL before it existed.
func (v *V0) colNull(table, column string) string {
	if v.cols[table+"."+column] {
		return table + "." + column
	}
	return "NULL"
}

// colNullText is a nullable JSONB column as text.
func (v *V0) colNullText(table, column string) string {
	if v.cols[table+"."+column] {
		return table + "." + column + "::text"
	}
	return "NULL"
}

func (v *V0) Messages(ctx context.Context, tree string) ([]app.Message, error) {
	var out []app.Message
	err := v.rows(ctx, func(scan func(...any) error) error {
		var m app.Message
		var data string
		if err := scan(&m.ID, &m.Session, &m.ParentID, &m.Role, &m.Model, &m.Mode, &m.AgentID, &m.AgentName, &data, &m.CreatedAt); err != nil {
			return err
		}
		m.Data = json.RawMessage(data)
		out = append(out, m)
		return nil
	}, `SELECT messages.id, messages.session_id, messages.parent_id, messages.role, COALESCE(messages.model, ''), `+
		v.col("messages", "mode", "''")+`, COALESCE(messages.agent_id, ''), COALESCE(agents.name, ''), messages.message_data::text,
	messages.created_at
FROM messages JOIN sessions ON sessions.id = messages.session_id LEFT JOIN agents ON agents.id = messages.agent_id
WHERE sessions.tree_id = ? ORDER BY messages.id`, tree)
	return out, err
}

func (v *V0) Compaction(ctx context.Context, session string) (*app.Compaction, error) {
	if !v.has("context_manifest") {
		return nil, nil
	}
	var c *app.Compaction
	err := v.rows(ctx, func(scan func(...any) error) error {
		var segs string
		c = &app.Compaction{Artifacts: map[int64]json.RawMessage{}}
		err := scan(&segs, &c.HighWater)
		c.Segments = json.RawMessage(segs)
		return err
	}, `SELECT segments::text, high_water_message_id FROM context_manifest WHERE session_id = ? ORDER BY id DESC LIMIT 1`, session)
	if err != nil || c == nil {
		return c, err
	}
	err = v.rows(ctx, func(scan func(...any) error) error {
		var id int64
		var data string
		err := scan(&id, &data)
		c.Artifacts[id] = json.RawMessage(data)
		return err
	}, `SELECT id, message_data::text FROM context_artifacts WHERE session_id = ?`, session)
	return c, err
}

// Runs reads the tree's runs and the user's acks; a run the old server
// left running without an execution ended interrupted when it next
// started, and reads as such here.
func (v *V0) Runs(ctx context.Context, user, tree string) ([]app.Run, []string, error) {
	var runs []app.Run
	if v.has("conversation_runs") {
		read := "false"
		if v.has("conversation_run_reads") {
			read = "EXISTS (SELECT 1 FROM conversation_run_reads rr WHERE rr.run_id = conversation_runs.run_id AND rr.user_id = ?)"
		}
		args := []any{tree}
		if read != "false" {
			args = []any{user, tree}
		}
		err := v.rows(ctx, func(scan func(...any) error) error {
			var r app.Run
			var stop *string
			if err := scan(&r.ID, &r.Session, &r.Status, &r.Final, &stop, &r.StartedAt, &r.Read); err != nil {
				return err
			}
			if stop != nil {
				raw := json.RawMessage(*stop)
				r.Stop = &raw
			}
			runs = append(runs, r)
			return nil
		}, `SELECT run_id, session_id, status, `+v.col("conversation_runs", "final_message_id", "0")+`, `+v.colNullText("conversation_runs", "stop")+`, started_at, `+read+
			` FROM conversation_runs WHERE tree_id = ? ORDER BY started_at, run_id`, args...)
		if err != nil {
			return nil, nil, err
		}
	}
	var unread []string
	if v.cols["sessions.marked_unread"] {
		err := v.rows(ctx, func(scan func(...any) error) error {
			var s string
			err := scan(&s)
			unread = append(unread, s)
			return err
		}, `SELECT id FROM sessions WHERE tree_id = ? AND marked_unread`, tree)
		if err != nil {
			return nil, nil, err
		}
	}
	return runs, unread, nil
}
