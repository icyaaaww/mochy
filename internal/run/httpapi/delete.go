package httpapi

import (
	"errors"
	"net/http"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// deleteBranch serves DELETE /branches/{id} with DeleteBranch: a deleted
// or missing branch is a success, so a repeated delete answers alike;
// another owner's branch is 404, never revealing that it exists.
func (h *Handler) deleteBranch(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, err := pathID[kernel.BranchID](r)
	if err == nil {
		_, err = h.del.Do(r.Context(), p.Owner, b)
	}
	if err == nil || errors.Is(err, convdomain.ErrBranchNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if code := deleteStatus(err); code != 0 {
		writeJSON(w, code, map[string]string{"error": http.StatusText(code)})
		return
	}
	writeError(w, r, err)
}

// deleteStatus is the status of a conversation error the delete returns,
// 0 for any other error: another owner's or a gone tree or branch is 404,
// a race that outlived the delete's reruns 409.
func deleteStatus(err error) int {
	switch {
	case errors.Is(err, convdomain.ErrForbidden), errors.Is(err, convdomain.ErrTreeNotFound),
		errors.Is(err, convdomain.ErrBranchDeleted), errors.Is(err, convdomain.ErrTreeDeleted):
		return http.StatusNotFound
	case errors.Is(err, convapp.ErrForkRace), errors.Is(err, convdomain.ErrMetaVersionConflict):
		return http.StatusConflict
	}
	return 0
}
