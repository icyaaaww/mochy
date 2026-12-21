package blobtest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

const shaHeader = "X-Mem-Sha256"

func (m *Mem) mac(parts ...string) string {
	h := hmac.New(sha256.New, m.secret)
	io.WriteString(h, strings.Join(parts, "\n"))
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Mem) SignedURL(_ context.Context, key string, o blob.SignOpts) (blob.Signed, error) {
	if err := blob.ValidKey(key); err != nil {
		return blob.Signed{}, err
	}
	if err := blob.CheckSignOpts(o); err != nil {
		return blob.Signed{}, err
	}
	expires := time.Unix(m.now().Add(o.TTL).Unix(), 0)
	exp := strconv.FormatInt(expires.Unix(), 10)
	q := url.Values{"exp": {exp}}
	sg := blob.Signed{Method: o.Method, Headers: http.Header{}}
	if o.Method == http.MethodPut {
		sha := hex.EncodeToString(o.SHA256[:])
		sg.Headers.Set("Content-Type", o.ContentType)
		sg.Headers.Set("If-None-Match", "*")
		sg.Headers.Set(shaHeader, sha)
		if o.Unmeasured {
			q.Set("unmeasured", "true")
			sg.Headers.Del(shaHeader)
			sg.Headers.Del("If-None-Match")
			q.Set("sig", m.mac(o.Method, key, exp, o.ContentType, "unmeasured"))
		} else {
			q.Set("sig", m.mac(o.Method, key, exp, o.ContentType, strconv.FormatInt(o.Size, 10), sha, "*"))
		}
	} else {
		q.Set("fn", o.Filename)
		if o.Attachment {
			q.Set("dl", "1")
			q.Set("sig", m.mac(o.Method, key, exp, o.Filename, "1"))
		} else {
			q.Set("sig", m.mac(o.Method, key, exp, o.Filename))
		}
	}
	sg.ExpiresAt = expires
	sg.URL = m.baseURL + "/b/" + url.PathEscape(key) + "?" + q.Encode()
	return sg, nil
}

func (m *Mem) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.URL.Path, "/b/")
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if !ok || err != nil || m.now().After(time.Unix(exp, 0)) {
		http.Error(w, "expired or malformed", http.StatusForbidden)
		return
	}
	var want string
	switch r.Method {
	case http.MethodGet:
		if dl := q.Get("dl"); dl != "" {
			want = m.mac(r.Method, key, q.Get("exp"), q.Get("fn"), dl)
		} else {
			want = m.mac(r.Method, key, q.Get("exp"), q.Get("fn"))
		}
	case http.MethodPut:
		want = m.mac(r.Method, key, q.Get("exp"), r.Header.Get("Content-Type"),
			strconv.FormatInt(r.ContentLength, 10), r.Header.Get(shaHeader), r.Header.Get("If-None-Match"))
		if q.Get("unmeasured") == "true" {
			want = m.mac(r.Method, key, q.Get("exp"), r.Header.Get("Content-Type"), "unmeasured")
		}
	}
	if want == "" || !hmac.Equal([]byte(want), []byte(q.Get("sig"))) {
		http.Error(w, "bad signature", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPut {
		m.servePut(w, r, key)
		return
	}
	m.serveGet(w, r, key, q.Get("fn"), q.Get("dl") == "1")
}

func (m *Mem) servePut(w http.ResponseWriter, r *http.Request, key string) {
	var sum blob.SHA256
	body := io.Reader(r.Body)
	b, err := hex.DecodeString(r.Header.Get(shaHeader))
	if r.URL.Query().Get("unmeasured") == "true" {
		var data []byte
		data, err = io.ReadAll(r.Body)
		hash := digest(data)
		b = hash[:]
		body = bytes.NewReader(data)
	}
	if err != nil || len(b) != len(sum) {
		http.Error(w, "bad sha256", http.StatusBadRequest)
		return
	}
	copy(sum[:], b)
	_, err = m.Put(r.Context(), key, body, blob.PutOpts{
		ContentType: r.Header.Get("Content-Type"), Size: r.ContentLength, SHA256: sum,
	})
	switch {
	case err == nil:
		w.WriteHeader(http.StatusCreated)
	case errors.Is(err, blob.ErrExists):
		http.Error(w, err.Error(), http.StatusPreconditionFailed)
	default:
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func (m *Mem) serveGet(w http.ResponseWriter, r *http.Request, key, filename string, attachment bool) {
	rc, info, err := m.Get(r.Context(), key, blob.Whole)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer rc.Close()
	ct, disp := blob.Download(info.ContentType, filename, attachment)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", disp)
	w.Header().Set("Content-Length", fmt.Sprint(info.Size))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	io.Copy(w, rc)
}
