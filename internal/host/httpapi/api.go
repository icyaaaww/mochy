package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
)

// apiStreamPatterns are the long-lived SSE and WebSocket routes under /api/
// whose request contexts must follow session revocation and expiry (Stream).
var apiStreamPatterns = []string{
	"POST /api/v1/chat",
	"GET /api/v1/sessions/activity/events",
	"GET /api/v1/sessions/{id}/events",
	"GET /api/v1/preferences/events",
	"GET /api/v1/containers/{id}/terminal",
}

// apiMux is everything under /api/: the public health probe, signed blob
// URLs and signed routes, the identity provider's login routes (public),
// identity's account routes (behind Rest), and the old frontend's API
// (streaming routes behind Stream, everything else behind Rest), all as
// stripped paths. The outer mux has already cleaned the full path, so a
// redirect for /api//x stays under /api.
func apiMux(c Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, health{Status: "healthy", Timestamp: time.Now().Unix(), Version: c.Version})
	})
	if c.Blob != nil {
		mux.Handle(app.BlobPath+"/", c.Blob)
	}
	if c.Signed != nil {
		mux.Handle(app.SignedPath+"/", c.Signed)
	}
	if rt := c.Identity.Routes(); rt != nil {
		mux.Handle("/api/auth/", http.StripPrefix("/api", rt))
	}
	if c.Account != nil {
		patterns, h := c.Account.AccountRoutes()
		for _, p := range patterns {
			mux.Handle("/api"+p, c.Rest(http.StripPrefix("/api", h)))
		}
	}
	if c.Daemon != nil {
		mux.Handle("/api/machine/", http.StripPrefix("/api", c.Daemon))
	}
	stripped := http.StripPrefix("/api", c.API)
	// Only a long-lived stream follows the drain: its ctx is cancelled so
	// an open one ends. An ordinary route already in flight runs to
	// completion, as the old server did until its process exited.
	stream := drainedAt(c.Drain, c.Stream(stripped))
	for _, p := range apiStreamPatterns {
		mux.Handle(p, stream)
	}
	mux.Handle("/api/", c.Rest(stripped))
	return mux
}

type health struct {
	Status    string `json:"status"`
	Timestamp int64  `json:"timestamp"`
	Version   string `json:"version"`
}

// cors is the old allow-all CORS: every response carries the headers and
// a preflight is answered 204 before routing or authentication.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS, PATCH")
		h.Set("Access-Control-Allow-Headers", "*")
		h.Set("Access-Control-Expose-Headers", "*")
		h.Set("Access-Control-Max-Age", "86400")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// drained ends the old routes once drain closes: a request to the old
// routes that arrives after the close has its connection dropped, as a
// client of the old server saw when that process exited. The old server
// never answered 5xx, and a cancelled ctx would otherwise reach
// authentication, which answers 503 for an error it cannot classify. A
// request already in flight is left alone, so an ordinary route completes
// as it did before the process left; only a stream follows the drain, by
// drainedAt around apiStreamPatterns and the native stream mounts.
func drained(drain <-chan struct{}, next http.Handler) http.Handler {
	if drain == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-drain:
			panic(http.ErrAbortHandler)
		default:
		}
		next.ServeHTTP(w, r)
	})
}

// drainedAt releases a long-lived request when drain closes: its ctx is
// cancelled with cause http.ErrServerClosed, so its reader ends instead of
// holding the shutdown. A stream that arrives after the close is handled
// by where it is mounted: /api streams first pass the outer drained
// (httpapi.go), so they are dropped on arrival like every late request; a
// native stream mount outside /api is not dropped, and its ctx is cancelled at
// once, so it ends instead.
func drainedAt(drain <-chan struct{}, next http.Handler) http.Handler {
	if drain == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancelCause(r.Context())
		defer cancel(nil)
		go func() {
			select {
			case <-drain:
				cancel(http.ErrServerClosed)
			case <-ctx.Done():
			}
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
