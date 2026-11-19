package launch

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Front is the origin the browser opens in old mode: the old server serves
// only /api, so Front serves the built frontend with the SPA fallback (as
// the frontend's nginx.conf does) and proxies /api/* to the server,
// flushing streams as they arrive.
type Front struct {
	srv *http.Server
	ln  net.Listener
}

// StartFront serves dist (empty serves no frontend: every page is 404)
// and proxies /api/ to api, on a free loopback port.
func StartFront(dist, api string) (*Front, error) {
	u, err := url.Parse(api)
	if err != nil {
		return nil, err
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = u.Scheme, u.Host
			r.Out.Host = r.In.Host
		},
		FlushInterval: -1,
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &Front{ln: ln}
	f.srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			rp.ServeHTTP(w, r)
			return
		}
		serveSPA(w, r, dist)
	})}
	go f.srv.Serve(ln)
	return f, nil
}

// serveSPA answers a file of dist when there is one, else index.html
// uncached. ServeContent, not ServeFile: ServeFile redirects
// ".../index.html" to "./".
func serveSPA(w http.ResponseWriter, r *http.Request, dist string) {
	if dist == "" {
		http.NotFound(w, r)
		return
	}
	name := filepath.Join(dist, filepath.FromSlash(path.Clean("/"+r.URL.Path)))
	if serveFile(w, r, name) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !serveFile(w, r, filepath.Join(dist, "index.html")) {
		http.NotFound(w, r)
	}
}

// serveFile serves name if it is a regular file and reports whether it did.
func serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return false
	}
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
	return true
}

// URL is the origin the browser opens.
func (f *Front) URL() string { return "http://" + f.ln.Addr().String() }

// Close stops serving.
func (f *Front) Close() { _ = f.srv.Close() }
