package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
)

// ReadJSON is POST /activity/branches/{id}/read: up_to is the read_up_to
// the client showed (D-act-16).
type ReadJSON struct {
	UpTo *kernel.Seq `json:"up_to"`
}

// AckJSON is POST /activity/trees/{id}/ack: the runs the client showed.
type AckJSON struct {
	Runs []kernel.RunID `json:"runs"`
}

func (h handler) read(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, ok := pathID[kernel.BranchID](w, r)
	if !ok {
		return
	}
	var body ReadJSON
	if !decodeStrict(w, r, &body) {
		return
	}
	if body.UpTo == nil || *body.UpTo < 0 {
		writeErr(w, r, errors.Join(errBadRequest, errors.New("up_to must be a version")))
		return
	}
	done(w, r, h.u.MarkRead.Do(r.Context(), p, b, *body.UpTo))
}

func (h handler) unread(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, ok := pathID[kernel.BranchID](w, r)
	if !ok {
		return
	}
	done(w, r, h.u.MarkUnread.Do(r.Context(), p, b))
}

func (h handler) ack(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	t, ok := pathID[kernel.TreeID](w, r)
	if !ok {
		return
	}
	var body AckJSON
	if !decodeStrict(w, r, &body) {
		return
	}
	if len(body.Runs) == 0 {
		writeErr(w, r, errors.Join(errBadRequest, errors.New("runs is empty")))
		return
	}
	done(w, r, h.u.AckRuns.Do(r.Context(), p, t, body.Runs))
}

func pathID[T kernel.TreeID | kernel.BranchID](w http.ResponseWriter, r *http.Request) (T, bool) {
	id, err := kernel.ParseID[T](r.PathValue("id"))
	if err != nil {
		writeErr(w, r, errors.Join(errBadRequest, err))
		return "", false
	}
	return id, true
}

// decodeStrict reads exactly one JSON object with known fields only: a
// missing, null or mistyped field is the handler's to reject, an unknown
// one or trailing data is a bad request here.
func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err = dec.Decode(v); err == nil && dec.More() {
			err = fmt.Errorf("trailing data after the body")
		}
	}
	if err != nil {
		writeErr(w, r, errors.Join(errBadRequest, err))
		return false
	}
	return true
}

func done(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
