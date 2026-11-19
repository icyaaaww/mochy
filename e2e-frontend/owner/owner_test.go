package owner

import "testing"

func TestForRequest(t *testing.T) {
	cases := []struct {
		method, path, pkg, backlog string
	}{
		{"POST", "/api/v1/chat", "host/compat/chat", ""},
		{"GET", "/api/v1/sessions/s1/events?offset=3", "host/compat/stream", ""},
		{"POST", "/api/v1/sessions/s1/cancel", "host/compat/chat", ""},
		{"POST", "/api/v1/runs/r1/cancel", "host/compat/chat", ""},
		{"GET", "/api/v1/sessions/active", "host/compat/chat", ""},
		{"POST", "/api/v1/sessions/s1/inbox", "host/compat/inbox", ""},
		{"PATCH", "/api/v1/sessions/s1/inbox/i1", "host/compat/inbox", ""},
		{"GET", "/api/v1/sessions/s1/questions", "host/compat/questions", ""},
		{"POST", "/api/v1/sessions/s1/questions/c1/answer", "host/compat/questions", ""},
		{"GET", "/api/v1/sessions/activity", "host/compat/activity", ""},
		{"GET", "/api/v1/sessions/activity/events", "host/compat/activity", ""},
		{"PUT", "/api/v1/sessions/s1/read", "host/compat/activity", ""},
		{"GET", "/api/v1/sessions/s1", "host/compat/sessions", ""},
		{"GET", "/api/v1/sessions/s1/tree", "host/compat/sessions", ""},
		{"GET", "/api/v1/sessions/s1/leaf", "host/compat/sessions", ""},
		{"PATCH", "/api/v1/sessions/s1", "host/compat/sessions", ""},
		{"DELETE", "/api/v1/sessions/s1", "host/compat/sessions", ""},
		{"GET", "/api/v1/preferences", "host/compat/prefs", ""},
		{"GET", "/api/v1/preferences/events", "host/compat/prefs", ""},
		{"POST", "/api/v1/files/presign-upload", "host/compat/files", ""},
		{"GET", "/api/v1/models", "host/compat/models", ""},
		{"PUT", "/api/v1/models/m1", "host/compat/models", ""},
		{"GET", "/api/v1/providers", "host/compat/models", ""},
		{"POST", "/api/v1/providers/p1/bindings", "host/compat/models", ""},
		{"GET", "/api/v1/request-formats", "host/compat/models", ""},
		{"GET", "/api/v1/agents", "host/compat/agents", ""},
		{"PUT", "/api/v1/agents/a1", "host/compat/agents", ""},
		{"GET", "/api/v1/registry/tools", "host/compat/agents", ""},
		{"GET", "/api/v1/skills", "host/compat/agents", ""},
		{"GET", "/api/health", "host/httpapi", ""},
		{"GET", "/", "host/httpapi", ""},
		{"GET", "/chat/abc", "host/httpapi", ""},
		{"GET", "/assets/index-1.js", "host/httpapi", ""},
		{"GET", "/api/auth/userinfo", "identity/httpapi", ""},
		{"GET", "/api/auth/login", "identity/oidc", ""},
		{"POST", "/api/v1/user/avatar", "identity/httpapi", ""},
		{"GET", "/api/v1/user/u1/avatar", "identity/httpapi", ""},
		{"GET", "/api/v1/machines", "host/compat/machines", ""},
		{"GET", "/api/v1/machines/m1/status", "host/compat/machines", ""},
		{"PUT", "/api/v1/sessions/s1/machine", "host/compat/sessions", ""},
		{"GET", "/api/v1/client-executors/ws", "machine", "MP-45"},
		{"GET", "/api/v1/sessions/s1/tasks", "tasks", "MP-34"},
		{"POST", "/api/v1/sessions/s1/tasks/t1/cancel", "tasks", "MP-34"},
		{"POST", "/api/v1/sessions/s1/switch-channel", "host/compat/chat", ""},
		{"GET", "/api/v1/experience/replays/x", "host/compat/experience", ""},
		{"PUT", "/api/v1/experience/turns/t1", "host/compat/experience", ""},
		{"GET", "/api/v1/cloud-space/files", "host/compat/cloudspace", ""},
		{"PUT", "/api/signed/cloud-space/g", "host/compat/cloudspace", ""},
		{"GET", "/api/v1/containers", "containers", "MP-41"},
		{"GET", "/api/v1/containers/c1/files", "containers", "MP-41"},
		{"GET", "/api/v1/usage/summary", "host/compat/models", ""},
		{"GET", "/eino/devops/graphs", "graph debug", "not ported"},
		{"GET", "/api/v1/nothing-here", Unassigned, ""},
		{"POST", "/somewhere", Unassigned, ""},
		{"GET", "/api/v1/sessions/s1/unknown/deeper", Unassigned, ""},
	}
	for _, c := range cases {
		got := ForRequest(c.method, c.path)
		if got.Package != c.pkg || got.Backlog != c.backlog {
			t.Errorf("ForRequest(%s %s) = %+v, want package %q backlog %q", c.method, c.path, got, c.pkg, c.backlog)
		}
		if got.Outside() != (c.backlog != "") {
			t.Errorf("ForRequest(%s %s).Outside() = %v", c.method, c.path, got.Outside())
		}
	}
}

func TestForEvent(t *testing.T) {
	cases := []struct{ path, typ, pkg string }{
		{"", "TEXT_MESSAGE_CONTENT", "host/compat/stream"},
		{"/api/v1/chat", "CUSTOM", "host/compat/stream"},
		{"/api/v1/sessions/s1/events", "RUN_STARTED", "host/compat/stream"},
		{"/api/v1/sessions/activity/events", "snapshot", "host/compat/activity"},
		{"/api/v1/preferences/events", "", "host/compat/prefs"},
		{"", "", Unassigned},
		{"/api/v1/elsewhere", "X", Unassigned},
	}
	for _, c := range cases {
		if got := ForEvent(c.path, c.typ); got.Package != c.pkg {
			t.Errorf("ForEvent(%q, %q) = %q, want %q", c.path, c.typ, got.Package, c.pkg)
		}
	}
}
