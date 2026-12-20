// Package experience is the old recording contract: the turn upload every
// signed-in user makes, and the admin's list, bundle and annotation under
// /v1/experience. The rules are capture's; the routes translate.
package experience

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
	"unicode"

	captureapp "github.com/mochyai/mochy/internal/capture/app"
	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
)

// maxTurnBytes bounds one turn upload, as the site's proxy does. The client
// stops keeping bodies at 16MB, so only a few bodiless events go past that.
const maxTurnBytes = 20 << 20

// maxAnnotation bounds an annotation body.
const maxAnnotation = 65536

type deps struct {
	upload     captureapp.UploadTurn
	recordings captureapp.Recordings
	clock      kernel.Clock
	log        *slog.Logger
}

// Register mounts the upload and the admin routes on mux; nothing when s
// has no recording use cases. Server replay, archived attachments, paged
// events, export and batch upload are gone: their paths fall to the compat
// 404.
func Register(mux *http.ServeMux, s kit.Services) {
	if s.Experience.Upload == nil {
		return
	}
	d := &deps{upload: *s.Experience.Upload, recordings: s.Experience.Recordings, clock: s.Clock, log: s.Log()}
	mux.HandleFunc("PUT /v1/experience/turns/{turn_id}", d.uploadTurn)
	mux.HandleFunc("GET /v1/experience/recordings", d.admin(d.list))
	mux.HandleFunc("GET /v1/experience/recordings/{id}/bundle", d.admin(d.bundle))
	mux.HandleFunc("PATCH /v1/experience/recordings/{id}", d.admin(d.annotate))
}

func jsonError(w http.ResponseWriter, status int, err error) {
	kit.JSON(w, status, map[string]string{"error": err.Error()})
}

var errAdmin = errors.New("admin access required")

// admin answers 403 before the route reads anything, as the old admin
// subrouter did; the use cases check again.
func (d *deps) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if identity.RequireAdmin(r.Context()) != nil {
			jsonError(w, http.StatusForbidden, errAdmin)
			return
		}
		h(w, r)
	}
}

var errUnauthenticated = errors.New("unauthenticated")

// uploadTurn: 400 means the turn is unreadable and never will be, 503 means
// retry the same turn, 200 settles it.
func (d *deps) uploadTurn(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		jsonError(w, http.StatusUnauthorized, errUnauthenticated)
		return
	}
	turnID, err := domain.ParseTurnID(r.PathValue("turn_id"))
	if err != nil {
		jsonError(w, http.StatusBadRequest, errors.New("turn id must be a UUID"))
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTurnBytes))
	if err != nil {
		jsonError(w, http.StatusBadRequest, captureapp.ErrInvalidTurn)
		return
	}
	redactedBody := redact.URLTokens(string(rawBody))
	var t captureapp.Turn
	if err := json.Unmarshal([]byte(redactedBody), &t); err != nil {
		jsonError(w, http.StatusBadRequest, captureapp.ErrInvalidTurn)
		return
	}
	res, err := d.upload.Do(r.Context(), p, turnID, t)
	switch {
	case errors.Is(err, captureapp.ErrInvalidTurn):
		jsonError(w, http.StatusBadRequest, captureapp.ErrInvalidTurn)
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "compat: experience turn not stored", "owner", p.Owner, "turn", turnID, "err", err)
		for _, e := range []error{captureapp.ErrConsentUnavailable, captureapp.ErrOwnershipUnavailable, captureapp.ErrStoreUnavailable} {
			if errors.Is(err, e) {
				jsonError(w, http.StatusServiceUnavailable, e)
				return
			}
		}
		jsonError(w, http.StatusInternalServerError, errors.New("internal error"))
		return
	}
	if len(res.Rejected) > 0 {
		d.log.WarnContext(r.Context(), "compat: experience upload rejected events", "owner", p.Owner, "turn", turnID, "rejected", res.Rejected)
	}
	kit.JSON(w, http.StatusOK, res)
}

// recordingPage is one page of the list; NextCursor is absent on the last.
type recordingPage struct {
	Items      []domain.Capture `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

func (d *deps) list(w http.ResponseWriter, r *http.Request) {
	q, err := captureQuery(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}
	rows, next, err := d.recordings.List(r.Context(), q)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	page := recordingPage{Items: rows}
	if next != nil {
		cursor, err := kernel.EncodePageCursor(next)
		if err != nil {
			d.fail(w, r, err)
			return
		}
		page.NextCursor = cursor
	}
	kit.JSON(w, http.StatusOK, page)
}

// fail answers a read the store could not serve.
func (d *deps) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, identity.ErrNotAdmin):
		jsonError(w, http.StatusForbidden, errAdmin)
	case errors.Is(err, domain.ErrCaptureNotFound):
		jsonError(w, http.StatusNotFound, domain.ErrCaptureNotFound)
	default:
		d.log.ErrorContext(r.Context(), "compat: experience recordings", "path", r.URL.Path, "err", err)
		jsonError(w, http.StatusInternalServerError, errors.New("internal error"))
	}
}

func captureQuery(r *http.Request) (domain.CaptureQuery, error) {
	v := r.URL.Query()
	q := domain.CaptureQuery{ID: v.Get("id"), Source: v.Get("source"), RunID: v.Get("run"), ThreadID: v.Get("thread"),
		UserID: v.Get("user"), Model: v.Get("model")}
	if raw := v.Get("regression"); raw != "" {
		regression, err := strconv.ParseBool(raw)
		if err != nil {
			return q, errors.New("regression must be true or false")
		}
		q.Regression = &regression
	}
	if raw := v.Get("errors_only"); raw != "" {
		errorsOnly, err := strconv.ParseBool(raw)
		if err != nil {
			return q, errors.New("errors_only must be true or false")
		}
		q.ErrorsOnly = errorsOnly
	}
	for _, t := range []struct {
		name string
		dst  *time.Time
	}{{"from", &q.From}, {"to", &q.To}} {
		if raw := v.Get(t.name); raw != "" {
			at, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				return q, errors.New(t.name + " must be an RFC 3339 time")
			}
			*t.dst = at
		}
	}
	if raw := v.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return q, errors.New("limit must be a positive number")
		}
		q.Limit = limit
	}
	if raw := v.Get("cursor"); raw != "" {
		var cursor domain.CaptureCursor
		if kernel.DecodePageCursor(raw, &cursor) != nil {
			return q, errors.New("invalid cursor")
		}
		q.After = &cursor
	}
	return q, nil
}

// bundle streams the stored gzip as it is; the client decodes it.
func (d *deps) bundle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, err := d.recordings.Bundle(r.Context(), id)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	defer body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+downloadName(id)+`.json"`)
	}
	if _, err := io.Copy(w, body); err != nil {
		// Headers are out: abort so the client sees a failed transfer, not a
		// truncated bundle.
		d.log.WarnContext(r.Context(), "compat: experience bundle aborted", "recording", id, "err", err)
		panic(http.ErrAbortHandler)
	}
}

// downloadName keeps letters, digits and dashes of a recording id.
func downloadName(id string) string {
	out := []rune(id)
	for i, r := range out {
		if !(r == '-' || r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))) {
			out[i] = '-'
		}
	}
	return "experience-" + string(out)
}

func (d *deps) annotate(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Name       string `json:"name"`
		Notes      string `json:"notes"`
		Regression bool   `json:"regression"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnnotation)).Decode(&p); err != nil {
		jsonError(w, http.StatusBadRequest, errors.New("invalid annotation"))
		return
	}
	if err := d.recordings.Annotate(r.Context(), r.PathValue("id"), p.Name, p.Notes, p.Regression); err != nil {
		d.fail(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"updated_at": d.clock.Now().UTC()})
}
