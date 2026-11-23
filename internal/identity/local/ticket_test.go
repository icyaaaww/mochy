package local_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/local"
)

// ticketed is a provider that requires tickets.
func ticketed() *local.Provider {
	p := local.New()
	p.RequireTickets()
	return p
}

// pageRequest is a direct local page load with ticket in its query.
func pageRequest(ticket string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:52538/?"+local.TicketParam+"="+ticket, nil)
	r.RemoteAddr, r.Host = "127.0.0.1:1", "127.0.0.1:52538"
	return r
}

// grant runs Grant and returns its error and the cookies it set.
func grant(p *local.Provider, r *http.Request) ([]*http.Cookie, error) {
	w := httptest.NewRecorder()
	err := p.Grant(w, r)
	return w.Result().Cookies(), err
}

// TestTicketGrantsOnce: under RequireTickets a page load gets the cookie
// for a ticket Ticket issued, once; the cookie then authenticates.
func TestTicketGrantsOnce(t *testing.T) {
	p := ticketed()
	tk := p.Ticket()
	cs, err := grant(p, pageRequest(tk))
	if err != nil || len(cs) != 1 || cs[0].Name != local.CookieName {
		t.Fatalf("first use: err %v, cookies %v", err, cs)
	}
	api := request("127.0.0.1:1", "127.0.0.1:52538")
	api.AddCookie(cs[0])
	if _, err := p.Authenticate(t.Context(), api); err != nil {
		t.Fatalf("granted cookie: %v", err)
	}
	if cs, err := grant(p, pageRequest(tk)); !errors.Is(err, identity.ErrRejected) || len(cs) != 0 {
		t.Fatalf("second use: err %v, cookies %v; want ErrRejected and none", err, cs)
	}
}

// TestTicketRequired: without a valid ticket or the cookie a local page
// load is refused, so a local process cannot get the token by asking.
func TestTicketRequired(t *testing.T) {
	p := ticketed()
	other := ticketed().Ticket()
	for name, tk := range map[string]string{"none": "", "unknown": "not-a-ticket", "other process": other} {
		t.Run(name, func(t *testing.T) {
			if cs, err := grant(p, pageRequest(tk)); !errors.Is(err, identity.ErrRejected) || len(cs) != 0 {
				t.Fatalf("err %v, cookies %v; want ErrRejected and none", err, cs)
			}
		})
	}
}

// TestTicketReloadKeepsCookie: a reload carries the cookie and no ticket;
// it passes and sets nothing new.
func TestTicketReloadKeepsCookie(t *testing.T) {
	p := ticketed()
	cs, err := grant(p, pageRequest(p.Ticket()))
	if err != nil || len(cs) != 1 {
		t.Fatalf("err %v, cookies %v", err, cs)
	}
	r := pageRequest("")
	r.AddCookie(cs[0])
	if set, err := grant(p, r); err != nil || len(set) != 0 {
		t.Fatalf("reload: err %v, cookies %v; want nil and none", err, set)
	}
}

// TestTicketStillDirectLocal: a valid ticket does not lift the loopback,
// Host and proxy rules, and a refused request does not spend it.
func TestTicketStillDirectLocal(t *testing.T) {
	p := ticketed()
	tk := p.Ticket()
	remote := pageRequest(tk)
	remote.RemoteAddr = "192.168.1.5:1"
	proxied := pageRequest(tk)
	proxied.Header.Set("X-Forwarded-For", "1.2.3.4")
	for name, r := range map[string]*http.Request{"remote": remote, "proxied": proxied} {
		if cs, err := grant(p, r); !errors.Is(err, identity.ErrRejected) || len(cs) != 0 {
			t.Fatalf("%s: err %v, cookies %v; want ErrRejected and none", name, err, cs)
		}
	}
	if cs, err := grant(p, pageRequest(tk)); err != nil || len(cs) != 1 {
		t.Fatalf("direct after refusals: err %v, cookies %v", err, cs)
	}
}

// TestNoTicketsGrantsDirectLocal: without RequireTickets every direct local
// page load is granted, as before.
func TestNoTicketsGrantsDirectLocal(t *testing.T) {
	p := local.New()
	if cs, err := grant(p, pageRequest("")); err != nil || len(cs) != 1 {
		t.Fatalf("err %v, cookies %v", err, cs)
	}
}
