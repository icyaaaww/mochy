// Package files is the old frontend's attachment routes over files/app:
// POST /v1/files/presign-upload signs a PUT of the localfs blob handler,
// POST /v1/files/upload-to-s3 stores a multipart upload through the
// server, and at the same path of the cloud space, GET
// /v1/files/download-url signs a GET of the caller's key.
// Bodies and errors are old internal/api/file_handler.go's.
package files

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// store is the files use cases the routes call.
type store interface {
	Presign(ctx context.Context, owner kernel.OwnerID, d filesdomain.Declared) (filesapp.Presigned, error)
	PresignNamed(ctx context.Context, owner kernel.OwnerID, dir, name, mediaType string) (filesapp.Presigned, error)
	Upload(ctx context.Context, r filesapp.UploadRequest) (filesapp.ObjectMeta, error)
	Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
}

// multipartHeadroom bounds multipart framing and form fields above maxUpload.
const multipartHeadroom = 64 << 10

type deps struct {
	files store
	// space, when set, takes the server uploads: the old system kept every
	// upload in the user's cloud space, so one sent for a chat shows there.
	space     *filesapp.Space
	maxUpload int64
	clock     kernel.Clock
	log       *slog.Logger
}

// Register mounts the old file routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{files: s.Files, space: s.Space, maxUpload: s.UploadLimit, clock: s.Clock, log: s.Log()}
	mux.HandleFunc("POST /v1/files/presign-upload", d.presign)
	mux.HandleFunc("POST /v1/files/upload-to-s3", d.upload)
	mux.HandleFunc("GET /v1/files/download-url", d.downloadURL)
}

func (d *deps) uploadLimit() int64 {
	if d.maxUpload > 0 {
		return d.maxUpload
	}
	return kit.MaxUploadBytes
}

// The old file error codes.
const (
	codeNoFile       = "no_file"
	codeTooLarge     = "file_too_large"
	codeUploadFailed = "upload_failed"
	codeInvalidInput = "invalid_input"
	codeDownloadURL  = "download_url_failed"
)

// fail writes the old {code, error} body.
func fail(w http.ResponseWriter, status int, code, msg string) {
	kit.JSON(w, status, map[string]string{"code": code, "error": msg})
}

// principal is the caller; host/httpapi authenticates every /api request.
func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
	}
	return p, ok
}

// expiresIn is the old expires_in: whole seconds until the URL expires.
func (d *deps) expiresIn(s filesapp.Signed) int {
	return int(s.ExpiresAt.Sub(d.clock.Now()) / time.Second)
}
