package local

import (
	"crypto/rand"
	"crypto/sha256"
	"sync"
)

// TicketParam is the query parameter of the page request that carries a
// ticket.
const TicketParam = "ticket"

// ticketState is the part of Provider the tickets keep.
type ticketState struct {
	requireTicket bool
	mu            sync.Mutex
	open          map[[sha256.Size]byte]struct{}
}

// RequireTickets makes Grant set the cookie only for a page request that
// carries an unused ticket from Ticket. Without it, any direct loopback
// request is granted the cookie, so any local process, or another OS
// user on the same machine, gets the token by asking for the page. Call it
// before serving.
func (p *Provider) RequireTickets() { p.requireTicket = true }

// Ticket returns a single-use ticket for one page load: the desktop shell
// puts it in the URL a window opens, and Grant trades it for the cookie.
func (p *Provider) Ticket() string {
	s := rand.Text()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open == nil {
		p.open = map[[sha256.Size]byte]struct{}{}
	}
	p.open[sha256.Sum256([]byte(s))] = struct{}{}
	return s
}

// take spends ticket s; an empty, unknown or spent ticket is false.
func (p *Provider) take(s string) bool {
	if s == "" {
		return false
	}
	d := sha256.Sum256([]byte(s))
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.open[d]; !ok {
		return false
	}
	delete(p.open, d)
	return true
}
