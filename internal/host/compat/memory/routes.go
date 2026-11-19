// Package memory is the old memory routes on memory's use cases:
// readiness and reset of the caller's memory. They are mounted only where
// memory is on, as the old router mounted them.
package memory

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
)

type deps struct{ svc *memoryapp.Service }

// Register mounts the routes on mux when s has memory.
func Register(mux *http.ServeMux, s kit.Services) {
	if s.Memory == nil {
		return
	}
	d := deps{svc: s.Memory}
	mux.HandleFunc("GET /v1/memories/readiness", d.readiness)
	mux.HandleFunc("DELETE /v1/memories", d.reset)
}

// readiness: ready once the summary is valid and one consolidation took
// at least min_consolidated_threads sources (default 20, 1-4096).
func (d deps) readiness(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	minimum := memorydomain.ReadinessThreshold
	if r.URL.Query().Has("min_consolidated_threads") {
		v, err := strconv.Atoi(r.URL.Query().Get("min_consolidated_threads"))
		if err != nil || v < 1 || v > 4096 {
			kit.JSON(w, http.StatusBadRequest, map[string]string{"error": "min_consolidated_threads must be between 1 and 4096"})
			return
		}
		minimum = v
	}
	st, err := d.svc.Readiness(r.Context(), p.Owner, minimum)
	if err != nil {
		kit.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"ready": st.Ready, "max_thread_count": st.MaxThreadCount, "valid_summary": st.ValidSummary})
}

// reset clears the caller's memory state and memory root, keeping their
// conversations and each session's memory mode.
func (d deps) reset(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	err := d.svc.Reset(r.Context(), p.Owner)
	if errors.Is(err, memoryapp.ErrBusy) {
		kit.JSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		kit.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
