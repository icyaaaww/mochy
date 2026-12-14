package stream

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// Started is the run metadata RUN_STARTED carries: Thread is the tree,
// Run the client's runId, Session the branch; Model is the catalog model
// id the request named (old service/chat.go reqModel, e.g. "m-two"), not
// its display name, and StartedAt the run's original start. Sign, when set,
// signs the stored images the stream shows; Subagents, when set, shows the
// rounds of the sub-agents the run delegated to.
type Started struct {
	Thread, Run, Session   string
	Agent, AgentName, Mode string
	Model                  string
	ImageParams            *runevent.ImageParams
	StartedAt              time.Time
	Sign                   ImageSigner
	Subagents              *Subagents
}

type runStarted struct {
	Type            runevent.EventType    `json:"type"`
	ThreadID        string                `json:"threadId"`
	RunID           string                `json:"runId"`
	SessionID       string                `json:"sessionId,omitempty"`
	AgentID         string                `json:"agentId,omitempty"`
	AgentName       string                `json:"agentName,omitempty"`
	Mode            string                `json:"mode,omitempty"`
	Model           string                `json:"model,omitempty"`
	ImageParams     *runevent.ImageParams `json:"imageParams,omitempty"`
	StartedAt       time.Time             `json:"startedAt,omitzero"`
	ProtocolVersion string                `json:"protocolVersion"`
	ResumeOffset    *int64                `json:"resumeOffset,omitempty"`
	LiveOffset      *int64                `json:"liveOffset,omitempty"`
	RoundAfter      string                `json:"roundAfter,omitempty"`
}

// namedPreset reports whether RUN_STARTED names the run's agent: the old
// one did only for a saved agent in agent mode; a chat-mode run or one on
// a built-in agent (the request named none) carries no agentId/agentName.
func (s Started) namedPreset() bool {
	return s.Agent != "" && s.Mode != modeChat && !agentdomain.IsBuiltinID(agentdomain.PresetID(s.Agent))
}

// modeChat is the old chat mode, whose runs never name an agent.
const modeChat = "chat"

// protocolVersion is what RUN_STARTED declares to the old frontend, fixed
// with the rest of this wire.
const protocolVersion = "1.0"

func (s Started) event(p Plan) runStarted {
	ev := runStarted{Type: runevent.RunStarted, ThreadID: s.Thread, RunID: s.Run, SessionID: s.Session,
		Mode: s.Mode, Model: s.Model, ImageParams: s.ImageParams, StartedAt: s.StartedAt,
		ProtocolVersion: protocolVersion, RoundAfter: string(p.RoundAfter)}
	if s.namedPreset() {
		ev.AgentID, ev.AgentName = s.Agent, s.AgentName
	}
	if p.Resumed {
		ev.ResumeOffset = &p.ResumeOffset
		if !p.Lost {
			ev.LiveOffset = &p.LiveOffset
		}
	}
	return ev
}

// Follow is execution's Follow of one stream from a cursor.
type Follow func(ctx context.Context, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error]

// Serve answers with the run's stream from p: RUN_STARTED, the chunks
// after p.ShowFrom re-encoded, then the terminal event at the Seal. A lost
// cursor, a Follow error that is not the request's own cancel, and a server
// shutdown drop the connection with no terminal event: the run has not
// ended for the client, which resyncs.
func Serve(w http.ResponseWriter, r *http.Request, s Started, p Plan, follow Follow) {
	p = settle(r.Context(), p, follow)
	out := newSSE(r.Context(), w)
	if out.event(noID, s.event(p)) != nil {
		return
	}
	if p.Lost {
		panic(http.ErrAbortHandler)
	}
	ctx := out.Context()
	stop := out.Keepalive(httpkit.Keepalive)
	err := run(ctx, out, s, p, follow)
	stop()
	if lost(ctx, err) {
		panic(http.ErrAbortHandler)
	}
}

// errNoSeal: the Follow sequence ended before the Seal.
var errNoSeal = errors.New("stream: ended before the seal")

func lost(ctx context.Context, err error) bool {
	if errors.Is(context.Cause(ctx), http.ErrServerClosed) {
		return true
	}
	return err != nil && ctx.Err() == nil && !errors.Is(err, httpkit.ErrWrite)
}
