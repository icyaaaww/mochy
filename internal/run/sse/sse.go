// Package sse is the native chat AG-UI SSE stream entry of run:
// GET /branches/{id}/events. Every chunk frame carries id "gen.offset", which
// a reconnecting client sends back as Last-Event-ID (or ?cursor=), or passes
// ?from=round to resume from the current in-progress round.
package sse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// ProtocolVersion is the native chat SSE protocol declared in RUN_STARTED.
const ProtocolVersion = "2.0"

// Keepalive is the interval of comment frames written after RUN_STARTED;
// WriteTimeout bounds each frame write.
const (
	Keepalive    = 2 * time.Second
	WriteTimeout = 10 * time.Second
)

// Config holds the concrete dependencies of the native chat SSE handler.
type Config struct {
	Queries *runapp.Queries
	Exec    *execapp.Service
	Files   *filesapp.Keys
	Models  *modelapp.Catalog
	Clock   kernel.Clock
	Log     *slog.Logger
}

type handler struct {
	queries *runapp.Queries
	exec    *execapp.Service
	files   *filesapp.Keys
	models  *modelapp.Catalog
	clk     kernel.Clock
	log     *slog.Logger
}

// Register adds GET /branches/{id}/events to mux.
func Register(mux *http.ServeMux, c Config) {
	clk := c.Clock
	if clk == nil {
		clk = wallclock.Clock{}
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	h := &handler{queries: c.Queries, exec: c.Exec, files: c.Files, models: c.Models, clk: clk, log: log}
	mux.HandleFunc("GET /branches/{id}/events", h.events)
}

// ParseCursor parses a Last-Event-ID or ?cursor= string "gen.offset";
// empty returns the zero cursor.
func ParseCursor(s string) (kernel.Cursor, error) {
	if s == "" {
		return kernel.Cursor{}, nil
	}
	g, o, ok := strings.Cut(s, ".")
	gen, gerr := strconv.ParseInt(g, 10, 64)
	off, oerr := strconv.ParseInt(o, 10, 64)
	if !ok || gerr != nil || oerr != nil || gen < 0 || off < 0 {
		return kernel.Cursor{}, fmt.Errorf("%w: %q", execdomain.ErrInvalidCursor, s)
	}
	return kernel.Cursor{Gen: gen, Offset: off}, nil
}

// FormatCursor encodes a chunk cursor as "gen.offset".
func FormatCursor(c kernel.Cursor) string { return fmt.Sprintf("%d.%d", c.Gen, c.Offset) }

type startedMeta struct {
	Thread    string
	Session   string
	Run       string
	Exec      string
	Agent     string
	AgentName string
	Mode      string
	Model     string
	StartedAt time.Time
}

type runStartedFrame struct {
	Type            runevent.EventType `json:"type"`
	ThreadID        string             `json:"threadId"`
	SessionID       string             `json:"sessionId"`
	RunID           string             `json:"runId"`
	ExecID          string             `json:"execId"`
	AgentID         string             `json:"agentId,omitempty"`
	AgentName       string             `json:"agentName,omitempty"`
	Mode            string             `json:"mode,omitempty"`
	Model           string             `json:"model,omitempty"`
	StartedAt       time.Time          `json:"startedAt,omitzero"`
	ProtocolVersion string             `json:"protocolVersion"`
	ResumeCursor    string             `json:"resumeCursor,omitempty"`
	LiveCursor      string             `json:"liveCursor,omitempty"`
	RoundAfter      string             `json:"roundAfter,omitempty"`
}

func (m startedMeta) namedPreset() bool {
	return m.Agent != "" && m.Mode != string(agentdomain.ModeChat) && !agentdomain.IsBuiltinID(agentdomain.PresetID(m.Agent))
}

func (m startedMeta) event(p Plan) runStartedFrame {
	ev := runStartedFrame{
		Type:            runevent.RunStarted,
		ThreadID:        m.Thread,
		SessionID:       m.Session,
		RunID:           m.Run,
		ExecID:          m.Exec,
		Mode:            m.Mode,
		Model:           m.Model,
		StartedAt:       m.StartedAt,
		ProtocolVersion: ProtocolVersion,
		RoundAfter:      string(p.RoundAfter),
	}
	if m.namedPreset() {
		ev.AgentID, ev.AgentName = m.Agent, m.AgentName
	}
	if p.Resumed {
		ev.ResumeCursor = p.ResumeCursor
		if !p.Lost {
			ev.LiveCursor = p.LiveCursor
		}
	}
	return ev
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok || p.Owner == "" {
		writeJSONError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	q := r.URL.Query()
	fromRound := q.Get("from") == "round"
	var cur kernel.Cursor
	var hasCursor bool
	if !fromRound {
		raw := r.Header.Get("Last-Event-ID")
		if raw == "" {
			raw = q.Get("cursor")
		}
		if raw != "" {
			cur, err = ParseCursor(raw)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid cursor")
				return
			}
			hasCursor = true
		}
	}
	var runID kernel.RunID
	if s := q.Get("run"); s != "" {
		runID, err = kernel.ParseID[kernel.RunID](s)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid run id")
			return
		}
	}
	rv, err := h.resolveRun(r.Context(), p, b, runID)
	switch {
	case errors.Is(err, rundomain.ErrRunNotFound):
		writeJSONError(w, http.StatusNotFound, "run not found")
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "run/sse: resolve run", "branch", b, "err", err)
		writeJSONError(w, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError))
		return
	}
	follow := func(ctx context.Context, c kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
		return h.exec.Follow(ctx, p, rv.Exec, c)
	}
	head, herr := h.exec.Head(r.Context(), p, rv.Exec)
	switch {
	case errors.Is(herr, execapp.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "run not found")
		return
	case herr != nil:
		h.log.ErrorContext(r.Context(), "run/sse: read stream head", "exec", rv.Exec, "err", herr)
		writeJSONError(w, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError))
		return
	}
	plan := Fresh()
	switch {
	case fromRound:
		plan = ResumeRound(head)
	case hasCursor || runID == "":
		plan = ResumeCursor(head, cur)
	}
	if plan.Done {
		writeJSONError(w, http.StatusNotFound, "run not found")
		return
	}
	plan = settle(r.Context(), plan, head, follow)
	meta := h.startedOf(r.Context(), p.Owner, rv)
	out := newWriter(w, h.clk)
	if out.event("", meta.event(plan)) != nil {
		return
	}
	if plan.Lost {
		panic(http.ErrAbortHandler)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stopKeepalive := out.keepalive(ctx)
	runErr := h.streamRun(ctx, out, p, rv.Exec, meta, plan, follow)
	stopKeepalive()
	if lost(r.Context(), runErr) {
		panic(http.ErrAbortHandler)
	}
}

func (h *handler) resolveRun(ctx context.Context, p kernel.Principal, b kernel.BranchID, runID kernel.RunID) (runapp.RunView, error) {
	if runID != "" {
		rv, err := h.queries.GetRun(ctx, p, runID)
		if err != nil {
			return runapp.RunView{}, err
		}
		if rv.Branch != b {
			return runapp.RunView{}, rundomain.ErrRunNotFound
		}
		return rv, nil
	}
	return h.queries.BranchRun(ctx, p, b)
}

func (h *handler) startedOf(ctx context.Context, owner kernel.OwnerID, rv runapp.RunView) startedMeta {
	runID := string(rv.AdmitKey)
	if runID == "" {
		runID = string(rv.ID)
	}
	m := startedMeta{
		Thread:    string(rv.Tree),
		Session:   string(rv.Branch),
		Run:       runID,
		Exec:      string(rv.Exec),
		Mode:      string(rv.Mode),
		StartedAt: rv.StartedAt,
	}
	if len(rv.Config.Body) == 0 {
		return m
	}
	cfg, err := agentapp.DecodeRunConfig(rv.Config.Body)
	if err != nil {
		h.log.WarnContext(ctx, "run/sse: decode run config", "run", rv.ID, "err", err)
		return m
	}
	m.Agent, m.AgentName, m.Model = string(cfg.Source.ID), cfg.Name, string(cfg.Model)
	if b, ok := agentdomain.FindBuiltin(cfg.Source.ID); ok {
		m.AgentName = b.Spec.Name
	} else if m.AgentName == "" {
		m.AgentName = m.Agent
	}
	if h.models != nil && cfg.Model != "" {
		entries, err := h.models.List(ctx, owner)
		if err != nil {
			h.log.WarnContext(ctx, "run/sse: model list", "err", err)
		} else if found := modelapp.FindModel(entries, string(cfg.Model)); found != nil {
			m.Model = found.Key
		}
	}
	return m
}

// errWrite wraps a failed frame write: the client disconnected, nothing is lost.
var errWrite = errors.New("run/sse: write failed")

// errNoSeal: the Follow sequence ended before the Seal chunk.
var errNoSeal = errors.New("run/sse: ended before the seal")

func lost(ctx context.Context, err error) bool {
	if errors.Is(context.Cause(ctx), http.ErrServerClosed) {
		return true
	}
	return err != nil && ctx.Err() == nil && !errors.Is(err, errWrite)
}

type writer struct {
	mu  sync.Mutex
	w   io.Writer
	rc  *http.ResponseController
	clk kernel.Clock
}

func newWriter(w http.ResponseWriter, clk kernel.Clock) *writer {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	return &writer{w: w, rc: http.NewResponseController(w), clk: clk}
}

// event writes ev as one SSE frame, stamping timestamp via the injected clock.
func (s *writer) event(id string, ev any) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if len(data) < 2 || data[0] != '{' {
		return fmt.Errorf("run/sse: event %T is not a JSON object", ev)
	}
	var b bytes.Buffer
	if id != "" {
		b.WriteString("id: " + id + "\n")
	}
	b.WriteString(`data: {"timestamp":` + strconv.FormatInt(s.clk.Now().UnixMilli(), 10))
	if len(data) > 2 {
		b.WriteByte(',')
	}
	b.Write(data[1:])
	b.WriteString("\n\n")
	return s.frame(b.Bytes())
}

func (s *writer) frame(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rc.SetWriteDeadline(s.clk.Now().Add(WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	if _, err := s.w.Write(b); err != nil {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	return nil
}

func (s *writer) keepalive(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(Keepalive)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.frame([]byte(": keepalive\n\n")) != nil {
					return
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
