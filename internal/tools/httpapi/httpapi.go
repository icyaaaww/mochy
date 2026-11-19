// Package httpapi is the tools REST entry: GET /tools lists the registered
// tools. host mounts the handler behind authentication.
package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/tools/app"
)

// Handler serves the tools routes. The request ctx must carry the
// Principal identity's middleware put there.
func Handler(c *app.Catalog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /tools", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := identity.PrincipalFrom(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, errorJSON{Code: "unauthorized", Message: "no authenticated caller"})
			return
		}
		writeJSON(w, http.StatusOK, toolsJSON{Tools: c.ListTools()})
	})
	return mux
}

type toolsJSON struct {
	Tools []app.ToolEntry `json:"tools"`
}

type errorJSON struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
