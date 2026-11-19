package files

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
)

// presignRequest is the old body plus size and sha256: a localfs signed
// PUT binds the length and digest, which the old body did not carry.
// Unmeasured uploads keep the old named path.
type presignRequest struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Path        string `json:"path"`
	Size        *int64 `json:"size"`
	SHA256      string `json:"sha256"`
}

// presignResponse is the old body plus the headers the PUT must carry.
type presignResponse struct {
	UploadURL string            `json:"upload_url"`
	S3Key     string            `json:"s3_key"`
	ExpiresIn int               `json:"expires_in"`
	Headers   map[string]string `json:"headers"`
}

func (d *deps) presign(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req presignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, codeInvalidInput, "invalid JSON body: "+err.Error())
		return
	}
	if req.Filename == "" {
		fail(w, http.StatusBadRequest, codeInvalidInput, "filename is required")
		return
	}
	rawType := req.ContentType
	ct := rawType
	if ct == "" {
		ct = "application/octet-stream"
	}
	var pre filesapp.Presigned
	var err error
	if req.Size == nil && req.SHA256 == "" && d.space != nil {
		name := filesdomain.CleanName(req.Filename)
		if name == "" {
			name = "uploaded_file"
		}
		pre, err = d.space.Presign(r.Context(), p.Owner, req.Path, name, rawType)
	} else {
		hash, herr := filesdomain.ParseContentHash(req.SHA256)
		if req.Size == nil || herr != nil {
			fail(w, http.StatusBadRequest, codeInvalidInput, "size and sha256 are required for a signed upload")
			return
		}
		pre, err = d.files.Presign(r.Context(), p.Owner, filesdomain.Declared{Size: *req.Size, Hash: hash,
			MediaType: ct, Name: filesdomain.SanitizeFilename(req.Filename)})
	}
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, codeTooLarge, err.Error())
		return
	case errors.Is(err, filesdomain.ErrInvalidDeclaration):
		fail(w, http.StatusBadRequest, codeInvalidInput, err.Error())
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "compat/files: presign", "err", err)
		fail(w, http.StatusInternalServerError, codeUploadFailed, "failed to generate presigned upload URL: "+err.Error())
		return
	}
	headers := map[string]string{}
	for k := range pre.Signed.Headers {
		headers[k] = pre.Signed.Headers.Get(k)
	}
	kit.JSON(w, http.StatusOK, presignResponse{UploadURL: pre.Signed.URL, S3Key: pre.Key,
		ExpiresIn: d.expiresIn(pre.Signed), Headers: headers})
}

func (d *deps) downloadURL(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("s3_key"))
	switch {
	case key == "":
		fail(w, http.StatusBadRequest, codeInvalidInput, "s3_key query parameter is required")
		return
	case !filesdomain.SafeKey(key):
		fail(w, http.StatusBadRequest, codeInvalidInput, "unsafe s3_key: must not contain '..' or start with '/'")
		return
	}
	s, err := d.files.Sign(r.Context(), p.Owner, key)
	switch {
	case errors.Is(err, filesdomain.ErrForbiddenKey):
		fail(w, http.StatusForbidden, "forbidden", "access denied: s3 key does not belong to caller")
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "compat/files: download url", "err", err)
		fail(w, http.StatusInternalServerError, codeDownloadURL, "failed to generate download URL: "+err.Error())
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"url": s.URL, "expires_in": d.expiresIn(s)})
}
