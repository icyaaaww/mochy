package localfs

import (
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

// Handler serves signed URLs. Mount it unauthenticated at the BaseURL path
// without stripping the prefix, e.g. mux.Handle("/blob/", s.Handler()); it
// checks every request's signature itself.
func (s *Store) Handler() http.Handler { return http.HandlerFunc(s.serve) }

func (s *Store) serve(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.URL.Path, s.basePath+"/")
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if !ok || err != nil || !time.Now().Before(time.Unix(exp, 0)) {
		http.Error(w, "expired or malformed URL", http.StatusForbidden)
		return
	}
	var want string
	switch r.Method {
	case http.MethodGet:
		if dl := q.Get("dl"); dl != "" {
			want = s.mac(r.Method, key, q.Get("exp"), q.Get("fn"), dl)
		} else {
			want = s.mac(r.Method, key, q.Get("exp"), q.Get("fn"))
		}
	case http.MethodPut:
		want = s.mac(r.Method, key, q.Get("exp"), r.Header.Get("Content-Type"),
			strconv.FormatInt(r.ContentLength, 10), r.Header.Get(shaHeader), r.Header.Get("If-None-Match"))
		if q.Get("unmeasured") == "true" {
			want = s.mac(r.Method, key, q.Get("exp"), r.Header.Get("Content-Type"), "unmeasured")
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !hmac.Equal([]byte(want), []byte(q.Get("sig"))) {
		http.Error(w, "bad signature", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPut {
		s.servePut(w, r, key)
		return
	}
	s.serveGet(w, r, key, q.Get("fn"), q.Get("dl") == "1")
}

// servePut goes through Put, so a signed upload is verified and created
// exactly like a direct one.
func (s *Store) servePut(w http.ResponseWriter, r *http.Request, key string) {
	var sum blob.SHA256
	b, err := hex.DecodeString(r.Header.Get(shaHeader))
	unmeasured := r.URL.Query().Get("unmeasured") == "true"
	if !unmeasured && (err != nil || len(b) != len(sum) || r.ContentLength < 0) {
		http.Error(w, "bad sha256 or length", http.StatusBadRequest)
		return
	}
	copy(sum[:], b)
	_, err = s.put(r.Context(), key, r.Body, blob.PutOpts{
		ContentType: r.Header.Get("Content-Type"), Size: r.ContentLength, SHA256: sum,
	}, unmeasured)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusCreated)
	case errors.Is(err, blob.ErrExists):
		http.Error(w, "object exists", http.StatusPreconditionFailed)
	case errors.Is(err, blob.ErrMismatch), errors.Is(err, blob.ErrInvalidKey):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		slog.ErrorContext(r.Context(), "blob/localfs: upload", "key", key, "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
	}
}

// serveGet never lets user content run under the app's origin: types outside
// blob.InlineSafe download as octet-stream, and every response carries
// nosniff and a CSP sandbox.
func (s *Store) serveGet(w http.ResponseWriter, r *http.Request, key, filename string, attachment bool) {
	f, info, err := s.open(key)
	switch {
	case errors.Is(err, blob.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "blob/localfs: read", "key", key, "err", err)
		http.Error(w, "read failed", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	ct, disp := blob.Download(info.ContentType, filename, attachment)
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", disp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("ETag", `"`+hex.EncodeToString(info.SHA256[:])+`"`)
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(f, headerLen, info.Size))
}
