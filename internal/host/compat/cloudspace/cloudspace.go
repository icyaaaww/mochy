// Package cloudspace is the old frontend's cloud space routes over files'
// Space: browse and search, upload, delete, folders, a download URL, the
// content with one byte range, and the batch upload plan whose uploads
// come back unauthenticated with a signed grant. Bodies, ids and errors
// are old internal/api/cloud_space_handler.go's and
// cloud_space_upload_plan.go's.
package cloudspace

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// The old page sizes.
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// PutPath is the signed upload route below app.SignedPath, with the grant
// as its last segment.
const PutPath = "/api/signed/cloud-space/"

type deps struct {
	space   *filesapp.Space
	maxSize int64
	clock   kernel.Clock
	log     *slog.Logger
}

// Register mounts the old cloud space routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	if s.Space == nil {
		return
	}
	d := &deps{space: s.Space, maxSize: s.UploadLimit, clock: s.Clock, log: s.Log()}
	mux.HandleFunc("GET /v1/cloud-space/files", d.listFiles)
	mux.HandleFunc("POST /v1/cloud-space/files", d.uploadFile)
	mux.HandleFunc("DELETE /v1/cloud-space/files/{id}", d.deleteFile)
	mux.HandleFunc("GET /v1/cloud-space/files/{id}/download-url", d.downloadURL)
	mux.HandleFunc("GET /v1/cloud-space/files/{id}/content", d.fileContent)
	mux.HandleFunc("POST /v1/cloud-space/upload-plan", d.uploadPlan)
	mux.HandleFunc("POST /v1/cloud-space/folders", d.createFolder)
	mux.HandleFunc("DELETE /v1/cloud-space/folders/{id}", d.deleteFolder)
}

// Signed is the handler host/httpapi mounts at app.SignedPath: the PUT of
// an upload the plan granted, which carries no credentials.
func Signed(s kit.Services) http.Handler {
	d := &deps{space: s.Space, maxSize: s.UploadLimit, clock: s.Clock, log: s.Log()}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+PutPath+"{grant}", d.putGranted)
	return mux
}

// principal is the caller; host/httpapi authenticates every /api request.
func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
	}
	return p, ok
}

// fail is the old {error} body.
func fail(w http.ResponseWriter, status int, msg string) {
	kit.JSON(w, status, map[string]string{"error": msg})
}

// apiError is the old {error: code, message} body.
func apiError(w http.ResponseWriter, status int, code, msg string) {
	kit.JSON(w, status, map[string]string{"error": code, "message": msg})
}

// encodeID is the old opaque id: the object key, base64url.
func encodeID(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

var (
	errBadID  = errors.New("invalid file id")
	errDenied = errors.New("access denied")
)

// keyOf is the owner's key of a path of their space; a folder's ends in '/'.
func keyOf(owner kernel.OwnerID, p string) string { return filesdomain.OwnerPrefix(owner) + p }

// decodeKey reverses encodeID and checks the key as the old
// ValidateS3KeyAccess did: safe, and under the caller's prefix. It returns
// the key's path in the caller's space, a folder's '/' kept.
func decodeKey(owner kernel.OwnerID, id string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return "", errBadID
	}
	key := string(b)
	if !filesdomain.OwnsKey(owner, key) {
		return "", errDenied
	}
	return strings.TrimPrefix(key, filesdomain.OwnerPrefix(owner)), nil
}

// rfc3339 is a time as the old listing wrote it; an entry written before
// its time was kept shows none.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// browsePath keeps a listed directory verbatim when it is a valid path,
// so folders named with spaces or non-ASCII stay navigable, and cleans
// anything else as the old SanitizePath did (old browsePath).
func browsePath(p string) string {
	p = strings.Trim(p, "/")
	if _, err := filesdomain.ParsePath(p); err == nil {
		return p
	}
	return filesdomain.CleanDir(p)
}
