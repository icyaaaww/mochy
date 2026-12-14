package oidc

import (
	"html/template"
	"net/http"
)

// A browser landing page only. Neither flow starts until a link is followed.
// Both links use the ordinary direct login contract, including return_to.
var loginChoice = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>选择登录方式</title>
<main>
<h1>选择登录方式</h1>
<p><a href="/api/auth/login?return_to={{.}}">继续登录</a></p>
<p>通行密钥是在旧站登记的？</p>
<p><a href="/api/auth/alternate/login?return_to={{.}}">使用旧站登录</a></p>
</main>
</html>`))

func (p *Provider) chooseLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	if err := loginChoice.Execute(w, p.returnTo(r.URL.Query().Get("return_to"))); err != nil {
		p.log.WarnContext(r.Context(), "oidc: could not render login choice")
	}
}
