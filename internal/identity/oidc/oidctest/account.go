package oidctest

import "net/http"

func (p *IdP) subjectOf(r *http.Request) (string, bool) {
	tok, ok := bearer(r)
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	a, found := p.access[tok]
	return a.subject, ok && found && now.Before(a.exp)
}

func (p *IdP) userinfo(w http.ResponseWriter, r *http.Request) {
	s, ok := p.subjectOf(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p.mu.Lock()
	if p.noInfo {
		p.mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	u := p.users[s]
	p.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"sub": s, "name": u.Name, "preferred_username": u.PreferredUsername,
		"email": u.Email, "email_verified": u.Email != "", "picture": u.Picture})
}

func (p *IdP) avatar(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	b, ok := p.avatars[r.PathValue("id")]
	ct := p.avatarCT
	p.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("ETag", `"a"`)
	_, _ = w.Write(b)
}
