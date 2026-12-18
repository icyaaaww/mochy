package sessions

import (
	"net/http"
	"time"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/msg"
)

// message is the old SessionMessage (old application.ChatResponse): the
// eino message with its history place. id and parent_id are message Nos,
// session the live branch that shows it.
type message struct {
	StartsBranch bool `json:"starts_branch,omitempty"`
	*msg.Message
	ID        int64       `json:"id,omitempty"`
	ParentID  *int64      `json:"parent_id,omitempty"`
	Model     string      `json:"model,omitempty"`
	AgentID   string      `json:"agent_id,omitempty"`
	Mode      string      `json:"mode,omitempty"`
	AgentName string      `json:"agent_name,omitempty"`
	Session   string      `json:"session,omitempty"`
	Branch    *branchInfo `json:"branch,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
	// ResponseMeta shadows the message's own, which history does not keep.
	ResponseMeta *responseMeta `json:"response_meta,omitempty"`
}

// responseMeta is eino's response_meta as the old history stored it; the server
// keeps the round's finish reason and usage.
type responseMeta struct {
	FinishReason string     `json:"finish_reason,omitempty"`
	Usage        *kit.Usage `json:"usage,omitempty"`
}

// branchInfo is the old sibling switcher of a message.
type branchInfo struct {
	Current int      `json:"current"`
	Total   int      `json:"total"`
	Options []option `json:"options"`
}

type option struct {
	MessageID int64  `json:"message_id"`
	SessionID string `json:"session_id"`
}

// contextStart is the old first message the model still sees raw.
type contextStart struct {
	MessageID int64  `json:"message_id"`
	UID       string `json:"message_uid,omitempty"`
}

type sessionResponse struct {
	Messages         []message     `json:"messages"`
	ContextStart     *contextStart `json:"context_start,omitempty"`
	InstructionsHash string        `json:"instructions_hash,omitempty"`
	EpochHasMemory   bool          `json:"epoch_has_memory,omitempty"`
}

// history answers the branch's whole visible path, ancestors included,
// with context_start once the path was compacted and instructions_hash once an
// Epoch has committed.
func (d *deps) history(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.branch(w, r)
	if !ok {
		return
	}
	h, err := d.rows.BranchRows(r.Context(), p.Owner, b)
	var out sessionResponse
	if err == nil {
		out.Messages, err = d.converter(p).messages(r.Context(), h.Rows)
	}
	if err != nil {
		d.fail(w, r, err)
		return
	}
	out.InstructionsHash = h.InstructionsHash
	out.EpochHasMemory = h.EpochHasMemory
	if h.ContextStart != 0 {
		out.ContextStart = &contextStart{MessageID: h.ContextStart}
		for _, m := range out.Messages {
			if m.ID == h.ContextStart {
				out.ContextStart.UID, _ = m.Extra[extraMessageUID].(string)
			}
		}
	}
	kit.JSON(w, http.StatusOK, out)
}

// tree answers every live branch's messages of {id}'s tree in one
// response, flat in No order, so the client needs no request per branch.
func (d *deps) tree(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.branch(w, r)
	if !ok {
		return
	}
	rows, err := d.rows.BranchTreeRows(r.Context(), p.Owner, b)
	var out sessionResponse
	if err == nil {
		out.Messages, err = d.converter(p).messages(r.Context(), rows)
	}
	if err != nil {
		d.fail(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, out)
}

// switcher is a row's sibling options in the old shape.
func switcher(s *convdomain.Siblings) *branchInfo {
	if s == nil {
		return nil
	}
	out := &branchInfo{Current: s.Current, Total: s.Total, Options: make([]option, len(s.Options))}
	for i, o := range s.Options {
		out.Options[i] = option{MessageID: o.No, SessionID: string(o.Branch)}
	}
	return out
}
