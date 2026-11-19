// Package sse is the AG-UI stream entry of an execution:
// GET /v1/executions/{id}/events. Every frame that moves the cursor
// carries id "gen.offset", which a reconnecting client sends back as
// Last-Event-ID. The first frame declares the protocol version; a new gen
// renders as round_reset(round) and an unknown cursor replays from zero
// after round_reset(0). A stream whose Follow fails, or that the server
// closes, aborts the connection with no terminal event: the execution has
// not ended, and the client reconnects.
package sse

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// ProtocolName is the CUSTOM event of the first frame; its value is
// {"version": agui.ProtocolVersion}.
const ProtocolName = "protocol"

// Keepalive is the interval of the comment frames written from the first
// frame on, idle or not: some client network paths hold the tail of a
// response until more bytes follow it.
const Keepalive = 2 * time.Second

// WriteTimeout bounds each frame, so a stalled client ends its stream
// instead of holding the handler.
const WriteTimeout = 10 * time.Second

// Follower is what the route calls; *app.Service satisfies it.
type Follower interface {
	GetStatus(ctx context.Context, p kernel.Principal, id kernel.ExecID) (app.StatusView, error)
	Follow(ctx context.Context, p kernel.Principal, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[app.FollowItem, error]
}

// Register adds the events route to mux.
func Register(mux *http.ServeMux, f Follower) {
	mux.HandleFunc("GET /v1/executions/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, f)
	})
}

// ParseCursor reads a Last-Event-ID "gen.offset"; empty is the start.
func ParseCursor(s string) (kernel.Cursor, error) {
	if s == "" {
		return kernel.Cursor{}, nil
	}
	g, o, ok := strings.Cut(s, ".")
	gen, gerr := strconv.ParseInt(g, 10, 64)
	off, oerr := strconv.ParseInt(o, 10, 64)
	if !ok || gerr != nil || oerr != nil || gen < 0 || off < 0 {
		return kernel.Cursor{}, fmt.Errorf("%w: %q", domain.ErrInvalidCursor, s)
	}
	return kernel.Cursor{Gen: gen, Offset: off}, nil
}

// FormatCursor is the event id of the chunk at c.
func FormatCursor(c kernel.Cursor) string { return fmt.Sprintf("%d.%d", c.Gen, c.Offset) }

func serve(w http.ResponseWriter, r *http.Request, f Follower) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}
	id, err := kernel.ParseID[kernel.ExecID](r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cur, err := ParseCursor(r.Header.Get("Last-Event-ID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, err := f.GetStatus(r.Context(), p, id)
	switch {
	case errors.Is(err, app.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &stream{w: w, rc: http.NewResponseController(w), status: st}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if err := s.run(ctx, f.Follow(ctx, p, id, cur)); lost(r.Context(), err) {
		panic(http.ErrAbortHandler)
	}
}

// lost reports whether the stream ended without the client being done: a
// Follow error other than the request's own cancel, or a server shutdown.
// net/http then drops the connection, which the client sees as an
// unexpected EOF; a write error or a client cancel just returns.
func lost(ctx context.Context, err error) bool {
	if errors.Is(context.Cause(ctx), http.ErrServerClosed) {
		return true
	}
	return errors.Is(err, errLost) && ctx.Err() == nil
}
