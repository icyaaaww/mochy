// Package compat is the old frontend's HTTP contract over the native use
// cases. host/httpapi mounts Handler at /api/ with the prefix stripped, so
// the routes here see the old /v1/... paths. Each subpackage registers its
// old patterns on the inner mux; a path no pattern matches is the old JSON
// 404 {code: NOT_FOUND}.
package compat

import (
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/activity"
	"github.com/mochyai/mochy/internal/host/compat/agents"
	"github.com/mochyai/mochy/internal/host/compat/chat"
	"github.com/mochyai/mochy/internal/host/compat/cloudspace"
	"github.com/mochyai/mochy/internal/host/compat/containers"
	"github.com/mochyai/mochy/internal/host/compat/experience"
	"github.com/mochyai/mochy/internal/host/compat/files"
	"github.com/mochyai/mochy/internal/host/compat/imports"
	"github.com/mochyai/mochy/internal/host/compat/inbox"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/host/compat/machines"
	"github.com/mochyai/mochy/internal/host/compat/memory"
	"github.com/mochyai/mochy/internal/host/compat/models"
	"github.com/mochyai/mochy/internal/host/compat/prefs"
	"github.com/mochyai/mochy/internal/host/compat/questions"
	"github.com/mochyai/mochy/internal/host/compat/sessions"
	"github.com/mochyai/mochy/internal/host/compat/tasks"
)

// errNoRoute is the text of the fallback 404.
var errNoRoute = errors.New("not found")

// Signed returns the routes host/httpapi mounts at app.SignedPath, which
// carry a signed grant instead of credentials.
func Signed(s kit.Services) http.Handler { return cloudspace.Signed(s) }

// Handler returns the compat routes over s.
func Handler(s kit.Services) http.Handler {
	mux := http.NewServeMux()
	chat.Register(mux, s)
	inbox.Register(mux, s)
	questions.Register(mux, s)
	models.Register(mux, s)
	agents.Register(mux, s)
	prefs.Register(mux, s)
	memory.Register(mux, s)
	experience.Register(mux, s)
	sessions.Register(mux, s)
	activity.Register(mux, s)
	files.Register(mux, s)
	cloudspace.Register(mux, s)
	tasks.Register(mux, s)
	imports.Register(mux, s)
	containers.Register(mux, s)
	machines.Register(mux, s)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		kit.Error(w, s.Log(), kit.CodeNotFound, errNoRoute)
	})
	return mux
}
