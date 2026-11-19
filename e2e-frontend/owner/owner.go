// Package owner assigns a failed request or a rejected stream event to the
// new server's package that owns it, or to the backlog item for a route phase 3
// does not port.
package owner

import (
	"net/http"
	"strings"
)

// Unassigned is the package of a path no rule names.
const Unassigned = "unassigned"

// Owner is who answers for one failure.
type Owner struct {
	Package string `json:"package"`
	Domain  string `json:"domain,omitempty"` // the domain packages behind it
	// Backlog is set for a route outside phase 3: the item that will port it.
	Backlog string `json:"backlog,omitempty"`
}

// Outside reports whether the route is not part of phase 3.
func (o Owner) Outside() bool { return o.Backlog != "" }

type rule struct {
	method  string // empty: any
	pattern string // "/"-separated; "*" one segment, a trailing "**" any rest
	owner   Owner
}

func pkg(p, domain string) Owner   { return Owner{Package: p, Domain: domain} }
func outside(p, item string) Owner { return Owner{Package: p, Backlog: item} }

var (
	chat       = pkg("host/compat/chat", "")
	stream     = pkg("host/compat/stream", "")
	inbox      = pkg("host/compat/inbox", "")
	questions  = pkg("host/compat/questions", "")
	activity   = pkg("host/compat/activity", "activity/*")
	sessions   = pkg("host/compat/sessions", "conversation/*")
	prefs      = pkg("host/compat/prefs", "")
	experience = pkg("host/compat/experience", "capture/*")
	files      = pkg("host/compat/files", "files/*")
	cloudSpace = pkg("host/compat/cloudspace", "files/*")
	models     = pkg("host/compat/models", "model/*")
	agents     = pkg("host/compat/agents", "agent/*")
	machines   = pkg("host/compat/machines", "machine/*")
	httpapi    = pkg("host/httpapi", "")
	// The login routes are the OIDC provider's, userinfo and the avatar
	// routes identity's own (the deployment keeps the profile); the
	// single-user form has none, so the old frontend runs without auth.
	oidc     = pkg("identity/oidc", "")
	identAPI = pkg("identity/httpapi", "")
)

// rules are tried in order; the first match wins, so a specific path sits
// before the "/v1/sessions/*" catch.
var rules = []rule{
	{"", "/api/health", httpapi},
	{"", "/api/auth/userinfo", identAPI},
	{"", "/api/auth/**", oidc},
	{"", "/api/v1/user/**", identAPI},
	{"", "/api/user/avatar", outside("identity", "identity (deferred)")},
	{"", "/api/v1/machines/**", machines},
	{"", "/api/v1/machines", machines},
	{"", "/api/v1/sessions/*/machine", sessions},
	{"", "/api/v1/client-executors/ws", outside("machine", "MP-45")},
	{"", "/api/v1/sessions/*/tasks/**", outside("tasks", "MP-34")},
	{"", "/api/v1/sessions/*/tasks", outside("tasks", "MP-34")},
	{"", "/api/v1/experience/**", experience},
	{"", "/api/v1/cloud-space/**", cloudSpace},
	{"", "/api/signed/cloud-space/**", cloudSpace},
	{"", "/api/v1/containers/**", outside("containers", "MP-41")},
	{"", "/api/v1/containers", outside("containers", "MP-41")},
	{"", "/api/v1/usage/summary", models},
	{"", "/eino/devops/**", outside("graph debug", "not ported")},

	{"", "/api/v1/chat", chat},
	{"", "/api/v1/sessions/activity/**", activity},
	{"", "/api/v1/sessions/activity", activity},
	{"", "/api/v1/sessions/active", chat},
	{"", "/api/v1/runs/*/cancel", chat},
	{"", "/api/v1/sessions/*/events", stream},
	{"", "/api/v1/sessions/*/cancel", chat},
	{"", "/api/v1/sessions/*/switch-channel", chat},
	{"", "/api/v1/sessions/*/inbox/**", inbox},
	{"", "/api/v1/sessions/*/inbox", inbox},
	{"", "/api/v1/sessions/*/questions/**", questions},
	{"", "/api/v1/sessions/*/questions", questions},
	{"", "/api/v1/sessions/*/read", activity},
	{"", "/api/v1/sessions/*/tree", sessions},
	{"", "/api/v1/sessions/*/leaf", sessions},
	{"", "/api/v1/sessions/*", sessions},
	{"", "/api/v1/preferences/**", prefs},
	{"", "/api/v1/preferences", prefs},
	{"", "/api/v1/files/**", files},
	{"", "/api/v1/models/**", models},
	{"", "/api/v1/models", models},
	{"", "/api/v1/providers/**", models},
	{"", "/api/v1/providers", models},
	{"", "/api/v1/request-formats", models},
	{"", "/api/v1/agents/**", agents},
	{"", "/api/v1/agents", agents},
	{"", "/api/v1/registry/**", agents},
	{"", "/api/v1/skills", agents},
}

// ForRequest names the owner of method path (a URL path, query ignored).
// A GET outside /api/ is the index or a frontend file host/httpapi serves.
func ForRequest(method, path string) Owner {
	path, _, _ = strings.Cut(path, "?")
	for _, r := range rules {
		if (r.method == "" || r.method == method) && match(r.pattern, path) {
			return r.owner
		}
	}
	if (method == http.MethodGet || method == http.MethodHead) && !strings.HasPrefix(path, "/api/") &&
		!strings.HasPrefix(path, "/eino/") {
		return httpapi
	}
	return Owner{Package: Unassigned}
}

func match(pattern, path string) bool {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range ps {
		if p == "**" {
			return len(xs) > i
		}
		if strings.HasSuffix(p, "**") {
			return len(xs) > i && strings.HasPrefix(xs[i], strings.TrimSuffix(p, "**"))
		}
		if i >= len(xs) || (p != "*" && p != xs[i]) || xs[i] == "" {
			return false
		}
	}
	return len(ps) == len(xs)
}

// ForEvent names the compat package that encodes a stream event the
// frontend's guards rejected: no request fails then, so the event is the
// only evidence. path is the stream's URL path; empty means the chat
// stream, the only one that carries AG-UI event types.
func ForEvent(path, typ string) Owner {
	switch o := ForRequest(http.MethodGet, path); o {
	case activity, prefs:
		return o
	}
	if path == "" || path == "/api/v1/chat" || match("/api/v1/sessions/*/events", path) {
		if typ != "" {
			return stream
		}
	}
	return Owner{Package: Unassigned}
}
