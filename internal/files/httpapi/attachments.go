package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
)

const (
	codeNoFile       = "no_file"
	codeTooLarge     = "file_too_large"
	codeUploadFailed = "upload_failed"
	codeInvalidInput = "invalid_input"
	codeDownloadURL  = "download_url_failed"
)

type presignRequest struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Path        string `json:"path"`
	Size        *int64 `json:"size"`
	SHA256      string `json:"sha256"`
}

type presignResponse struct {
	UploadURL string            `json:"upload_url"`
	S3Key     string            `json:"s3_key"`
	ExpiresIn int               `json:"expires_in"`
	Headers   map[string]string `json:"headers"`
}

type uploadMeta struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

type uploadResponse struct {
	S3Key string     `json:"s3_key"`
	Meta  uploadMeta `json:"meta"`
}

// presign mints a signed PUT for a client upload. When size and sha256 are
// omitted it reserves an unmeasured staged upload whose body is committed on
// first use; otherwise it requires size and sha256 and signs a measured
// attachment PUT.
func (d *deps) presign(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var req presignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidInput, "invalid JSON body: "+err.Error())
		return
	}
	if req.Filename == "" {
		writeError(w, http.StatusBadRequest, codeInvalidInput, "filename is required")
		return
	}
	rawType := req.ContentType
	ct := rawType
	if ct == "" {
		ct = "application/octet-stream"
	}
	var pre app.Presigned
	var err error
	if req.Size == nil && req.SHA256 == "" {
		name := domain.CleanName(req.Filename)
		if name == "" {
			name = "uploaded_file"
		}
		pre, err = d.keys.PresignNamed(r.Context(), p.Owner, req.Path, name, rawType)
	} else {
		hash, herr := domain.ParseContentHash(req.SHA256)
		if req.Size == nil || herr != nil {
			writeError(w, http.StatusBadRequest, codeInvalidInput, "size and sha256 are required for a signed upload")
			return
		}
		pre, err = d.keys.Presign(r.Context(), p.Owner, domain.Declared{
			Size:      *req.Size,
			Hash:      hash,
			MediaType: ct,
			Name:      domain.SanitizeFilename(req.Filename),
		})
	}
	switch {
	case errors.Is(err, domain.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, err.Error())
		return
	case errors.Is(err, domain.ErrInvalidDeclaration):
		writeError(w, http.StatusBadRequest, codeInvalidInput, err.Error())
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "files/httpapi: presign", "err", err)
		writeError(w, http.StatusInternalServerError, codeUploadFailed, "failed to generate presigned upload URL")
		return
	}
	headers := make(map[string]string, len(pre.Signed.Headers))
	for k := range pre.Signed.Headers {
		headers[k] = pre.Signed.Headers.Get(k)
	}
	writeJSON(w, http.StatusOK, presignResponse{
		UploadURL: pre.Signed.URL,
		S3Key:     pre.Key,
		ExpiresIn: d.expiresIn(pre.Signed),
		Headers:   headers,
	})
}

type multipartFile struct {
	name      string
	dir       string
	mediaType string
	data      []byte
}

// readMultipartFile enforces the configured size cap, parses the multipart
// "file" field, cleans the filename, and sniffs the media type when omitted.
// On failure it writes the HTTP error response and returns ok == false.
func (d *deps) readMultipartFile(w http.ResponseWriter, r *http.Request) (multipartFile, bool) {
	maxBytes := d.maxSize
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+multipartHeadroom)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
			return multipartFile{}, false
		}
		writeError(w, http.StatusBadRequest, codeNoFile, "failed to parse multipart form: "+err.Error())
		return multipartFile{}, false
	}
	defer func() {
		if r.MultipartForm != nil {
			if err := r.MultipartForm.RemoveAll(); err != nil {
				d.log.WarnContext(r.Context(), "files/httpapi: cleanup multipart form", "err", err)
			}
		}
	}()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, codeNoFile, "file field is required: "+err.Error())
		return multipartFile{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
			return multipartFile{}, false
		}
		d.log.ErrorContext(r.Context(), "files/httpapi: read upload", "err", err)
		writeError(w, http.StatusInternalServerError, codeUploadFailed, "failed to read file")
		return multipartFile{}, false
	}
	if int64(len(data)) > maxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
		return multipartFile{}, false
	}
	ct := header.Header.Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	name := domain.CleanName(header.Filename)
	if name == "" {
		name = "uploaded_file"
	}
	return multipartFile{name: name, dir: r.FormValue("path"), mediaType: ct, data: data}, true
}

// upload stores a multipart file through the server. When Space is configured,
// it delegates to Space.Upload so both the committed attachment and the
// matching cloud-space entry are written (keeping uploaded chat images visible
// in Cloud Space).
func (d *deps) upload(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	f, ok := d.readMultipartFile(w, r)
	if !ok {
		return
	}
	kind := app.UploadFile
	if _, image := domain.ImageMediaType(f.mediaType); image {
		kind = app.UploadImage
	}
	up := app.UploadRequest{
		Actor:     domain.Actor{Owner: p.Owner},
		Kind:      kind,
		Dir:       f.dir,
		Filename:  f.name,
		MediaType: f.mediaType,
		Data:      f.data,
	}
	var (
		m   app.ObjectMeta
		err error
	)
	if d.space != nil {
		m, err = d.space.Upload(r.Context(), up)
	} else {
		m, err = d.keys.Upload(r.Context(), up)
	}
	switch {
	case errors.Is(err, domain.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", d.maxSize))
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "files/httpapi: upload", "err", err)
		writeError(w, http.StatusInternalServerError, codeUploadFailed, "failed to upload file")
		return
	}
	writeJSON(w, http.StatusOK, uploadResponse{
		S3Key: m.Key,
		Meta:  uploadMeta{Name: m.Name, Size: m.Size, ContentType: f.mediaType},
	})
}

func (d *deps) downloadURL(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("s3_key"))
	switch {
	case key == "":
		writeError(w, http.StatusBadRequest, codeInvalidInput, "s3_key query parameter is required")
		return
	case !domain.SafeKey(key):
		writeError(w, http.StatusBadRequest, codeInvalidInput, "unsafe s3_key: must not contain '..' or start with '/'")
		return
	}
	s, err := d.keys.Sign(r.Context(), p.Owner, key)
	switch {
	case errors.Is(err, domain.ErrForbiddenKey):
		writeError(w, http.StatusForbidden, "forbidden", "access denied: s3 key does not belong to caller")
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "files/httpapi: download url", "err", err)
		writeError(w, http.StatusInternalServerError, codeDownloadURL, "failed to generate download URL")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": s.URL, "expires_in": d.expiresIn(s)})
}
