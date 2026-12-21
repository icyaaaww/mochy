package httpapi

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/identity"
)

// withFrontend sends a GET or HEAD that no pattern of mux matches, with
// any method, to files. A pattern registered as "/" would also take
// requests whose path matches with another method, turning their 405 into
// a page.
func withFrontend(mux *http.ServeMux, files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && unrouted(mux, r) {
			files.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var probeMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
	http.MethodDelete, http.MethodOptions}

// resolveMuxPattern matches r against mux, recursively descending into nested
// *http.ServeMux handlers mounted at "/". A leaf catch-all "/" returns "".
func resolveMuxPattern(mux *http.ServeMux, r *http.Request) string {
	for mux != nil {
		h, pat := mux.Handler(r)
		if pat == "" {
			return ""
		}
		if pat != "/" {
			return pat
		}
		inner, ok := h.(*http.ServeMux)
		if !ok {
			return ""
		}
		mux = inner
	}
	return ""
}

// probePattern returns the first non-catch-all ServeMux pattern matching r's
// path under any standard HTTP method.
func probePattern(mux *http.ServeMux, r *http.Request) string {
	probe := *r
	for _, m := range probeMethods {
		probe.Method = m
		if p := resolveMuxPattern(mux, &probe); p != "" {
			return p
		}
	}
	return ""
}

// unrouted reports whether r's path matches no pattern under any method.
func unrouted(mux *http.ServeMux, r *http.Request) bool {
	return probePattern(mux, r) == ""
}

// frontend answers every path no route claims: with files, a GET or HEAD
// serves the file at the path or else index.html (the SPA fallback);
// anything else is 404. Before index.html is served, a provider that
// implements identity.BrowserGrant grants the page its credential.
func frontend(files fs.FS, idp identity.Provider) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if files == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if st, err := fs.Stat(files, name); err == nil && !st.IsDir() && name != "index.html" {
			http.ServeFileFS(w, r, files, name)
			return
		}
		serveIndex(w, r, files, idp)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, files fs.FS, idp identity.Provider) {
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if g, ok := idp.(identity.BrowserGrant); ok {
		gw := &wrote{ResponseWriter: w}
		if err := g.Grant(gw, r); err != nil {
			if !gw.done {
				refuse(w, err)
			}
			return
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
}

// refuse answers a failed grant: 403 for identity.ErrRejected, 503 for
// anything else, never with the error text.
func refuse(w http.ResponseWriter, err error) {
	if errors.Is(err, identity.ErrRejected) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.Error(w, "service unavailable", http.StatusServiceUnavailable)
}

// wrote tells whether a grant answered the request itself.
type wrote struct {
	http.ResponseWriter
	done bool
}

func (w *wrote) WriteHeader(code int) { w.done = true; w.ResponseWriter.WriteHeader(code) }
func (w *wrote) Write(b []byte) (int, error) {
	w.done = true
	return w.ResponseWriter.Write(b)
}
