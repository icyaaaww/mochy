package data

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Only the latest generation contributes output. An ordinary read fetches the running tool labels alone.
func (r RunReader) RunningSessionTools(sn store.Snapshot, owner kernel.OwnerID, b kernel.BranchID, run kernel.RunID, outputs bool, budget int) ([]app.SessionTool, error) {
	q := query.Of(sn)
	from := ` FROM execution_executions e WHERE e.owner=? AND e.branch=? AND e.parent=? AND e.kind='tool' AND e.state IN ('live','stopping')`
	args := []any{string(owner), string(b), string(run)}
	rows, err := q.Query("SELECT e.id,e.call_id,e.tool,e.state"+from+" ORDER BY e.started_at,e.id", args...)
	if err != nil {
		return nil, err
	}
	var tools []app.SessionTool
	for rows.Next() {
		var t app.SessionTool
		if err := rows.Scan(&t.ID, &t.Call, &t.Name, &t.State); err != nil {
			rows.Close()
			return nil, err
		}
		tools = append(tools, t)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !outputs || len(tools) == 0 {
		return tools, nil
	}
	// The zero byte ends the v1 binary header and cannot appear in JSON. This
	// prefix therefore identifies a top-level progress event from our emitter.
	// Other encodings go through the ordinary event decoder.
	progress := []byte("\x00" + `{"type":"CUSTOM","name":"` + app.ProgressEvent + `",`)
	candidate := query.Pick(r.db.Engine(), "position(?::bytea in data)=0", "instr(data,?)=0")
	for i := range tools {
		if err := sessionToolOutput(q, &tools[i], budget, candidate, progress); err != nil {
			return nil, err
		}
	}
	return tools, nil
}

// Tool streams interleave output and progress records. Read small indexed pages
// from the current generation until the preview is full or the stream ends.
// If unread records remain, the exact total is unknown.
func sessionToolOutput(q query.Q, t *app.SessionTool, budget int, candidate string, progress []byte) error {
	var after, last int64
	id := string(t.ID)
	err := q.QueryRow(`SELECT COALESCE((SELECT MAX(seq) FROM execution_stream WHERE key=? AND type=?),0),
        COALESCE((SELECT MAX(seq) FROM execution_stream WHERE key=? AND type=?),0)`,
		id, string(domain.ChunkGenStart), id, string(domain.ChunkData)).Scan(&after, &last)
	if err != nil {
		return err
	}
	var raw strings.Builder
	redacted := ""
	chars := 0
	rawRunes := 0
	lookaheadStart := -1
	const (
		pageSize       = 16
		tokenLookahead = 256
	)
	needsLookahead := func() bool {
		if lookaheadStart >= 0 && rawRunes-lookaheadStart > tokenLookahead {
			return false
		}
		return redact.EndsWithPotentialSecret(raw.String())
	}
	for after < last && (chars <= budget || needsLookahead()) {
		rem := budget - chars + 1
		if rem < 1 {
			rem = 1
		}
		limit := min(pageSize, rem)
		rows, err := q.Query(`SELECT seq,type,ver,data,at FROM execution_stream
            WHERE key=? AND type=? AND seq>? AND (ver<>? OR `+candidate+`) ORDER BY seq LIMIT ?`,
			id, string(domain.ChunkData), after, int64(codecVer), progress, int64(limit))
		if err != nil {
			return err
		}
		read := 0
		brokeEarly := false
		for rows.Next() {
			read++
			var r store.Record
			if err := rows.Scan(&r.Seq, &r.Type, &r.Ver, &r.Data, &r.At); err != nil {
				rows.Close()
				return err
			}
			after = int64(r.Seq)
			text, err := toolOutputText(r)
			if err != nil {
				rows.Close()
				return err
			}
			raw.WriteString(text)
			rawRunes += utf8.RuneCountInString(text)
			if rawRunes > budget && !needsLookahead() {
				brokeEarly = true
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		// Redact once per page (avoiding O(N^2) per-row regex scans) before
		// measuring or truncating to budget.
		if read > 0 {
			redacted = redact.Secrets(raw.String())
			chars = utf8.RuneCountInString(redacted)
			if chars > budget && lookaheadStart < 0 {
				lookaheadStart = rawRunes
			}
		}
		if !brokeEarly && read < limit {
			// Candidate rows are exhausted (any remaining stream records up to
			// last are filtered progress events). Advance unconditionally so
			// lookahead never loops on trailing progress records.
			after = last
		}
	}
	if chars > budget {
		t.Output = string([]rune(redacted)[:budget])
	} else {
		t.Output = redacted
	}
	if after >= last {
		t.Length = new(chars)
	}
	t.Truncated = chars > budget
	return nil
}

func toolOutputText(r store.Record) (string, error) {
	chunk, err := decodeChunk(r)
	if err != nil {
		return "", err
	}
	var ev runevent.Event
	if err := json.Unmarshal(chunk.Payload, &ev); err != nil {
		return "", err
	}
	if ev.Type != runevent.Custom || ev.Name != app.OutputEvent {
		return "", nil
	}
	var text string
	err = json.Unmarshal(ev.Value, &text)
	return text, err
}
