package kit

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

// The old error codes. Every INVALID_* code is a 400.
const (
	CodeNotFound           = "NOT_FOUND"
	CodeForbidden          = "forbidden"
	CodeServiceUnavailable = "SERVICE_UNAVAILABLE"
	CodeRunConflict        = "RUN_CONFLICT"
	CodeRunActive          = "RUN_ACTIVE"
	CodeInboxNotPending    = "INBOX_NOT_PENDING"
	CodeInboxCapacity      = "INBOX_CAPACITY"
	CodeInvalidInboxItem   = "INVALID_INBOX_ITEM"
	CodeQuestionNotPending = "QUESTION_NOT_PENDING"
	CodeInternal           = "INTERNAL"
)

// ErrNoBranch: the addressed branch does not exist or is deleted.
var ErrNoBranch = errors.New("compat: no such branch")

// statusOf is the old status table.
var statusOf = map[string]int{
	CodeNotFound:           http.StatusNotFound,
	CodeForbidden:          http.StatusForbidden,
	CodeServiceUnavailable: http.StatusServiceUnavailable,
	CodeRunConflict:        http.StatusConflict,
	CodeRunActive:          http.StatusConflict,
	CodeInboxNotPending:    http.StatusConflict,
	CodeInboxCapacity:      http.StatusTooManyRequests,
	CodeQuestionNotPending: http.StatusConflict,
	CodeInternal:           http.StatusInternalServerError,
}

// Status is the HTTP status of an old code; an unknown code is a 500.
func Status(code string) int {
	if s, ok := statusOf[code]; ok {
		return s
	}
	if strings.HasPrefix(code, "INVALID_") {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// internalMessage replaces the text of every 5xx but 503, as the old
// handlers did, so store errors never reach the client.
const internalMessage = "internal error"

// Error writes the old error body {code, error} with the status of code.
// A 5xx is logged with err; its text reaches the client only for 503.
func Error(w http.ResponseWriter, log *slog.Logger, code string, err error) {
	status := Status(code)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if status >= 500 {
		log.Error("compat: request failed", "status", status, "code", code, "err", err)
		if status != http.StatusServiceUnavailable {
			msg = internalMessage
		}
	}
	JSON(w, status, map[string]string{"code": code, "error": msg})
}

// JSON writes v as the JSON body with status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
