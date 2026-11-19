// Package pgwire is a counting proxy between a server under test and
// PostgreSQL. It forwards every byte unchanged and counts what the client
// asks of the database: statements, transactions and round trips. The
// count is taken on the wire, so it needs nothing built into the server
// and holds for any client.
package pgwire

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"strings"
	"sync"
)

// Counts are what the clients asked since the proxy started.
type Counts struct {
	// Statements are the Query and Execute messages that are neither
	// transaction control nor empty (a ping).
	Statements int64 `json:"statements"`
	// Transactions are the BEGIN and START TRANSACTION statements.
	Transactions int64 `json:"transactions"`
	// RoundTrips are the ReadyForQuery messages after each connection's
	// startup: each is one wait of the client for the server.
	RoundTrips  int64 `json:"round_trips"`
	Connections int64 `json:"connections"`
	// Uncounted are connections the proxy forwarded without reading
	// (TLS, a cancel request, a startup it does not know).
	Uncounted int64 `json:"uncounted"`
	// ByQuery is Statements by query text, whitespace folded, cut at 120
	// characters.
	ByQuery map[string]int64 `json:"by_query,omitempty"`
}

// Sub is c - o: what was asked between two snapshots.
func (c Counts) Sub(o Counts) Counts {
	d := Counts{Statements: c.Statements - o.Statements, Transactions: c.Transactions - o.Transactions,
		RoundTrips: c.RoundTrips - o.RoundTrips, Connections: c.Connections - o.Connections,
		Uncounted: c.Uncounted - o.Uncounted, ByQuery: map[string]int64{}}
	for q, n := range c.ByQuery {
		if n -= o.ByQuery[q]; n != 0 {
			d.ByQuery[q] = n
		}
	}
	return d
}

// Proxy listens on a loopback port and forwards each connection to target.
type Proxy struct {
	ln     net.Listener
	target string
	wg     sync.WaitGroup

	mu    sync.Mutex
	c     Counts
	conns map[net.Conn]bool
}

// Listen starts a proxy to target (host:port).
func Listen(target string) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: ln, target: target, c: Counts{ByQuery: map[string]int64{}}, conns: map[net.Conn]bool{}}
	p.wg.Go(p.accept)
	return p, nil
}

// Via returns dsn with its host and port replaced by the proxy's.
func (p *Proxy) Via(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("pgwire: bad DSN %q", dsn)
	}
	u.Host = p.ln.Addr().String()
	return u.String(), nil
}

// Target is the host:port of dsn, for Listen.
func Target(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("pgwire: bad DSN %q", dsn)
	}
	if u.Port() == "" {
		return net.JoinHostPort(u.Hostname(), "5432"), nil
	}
	return u.Host, nil
}

// Counts is a snapshot of the counts so far.
func (p *Proxy) Counts() Counts {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.c
	c.ByQuery = maps.Clone(p.c.ByQuery)
	return c
}

// Close stops accepting, closes every open connection and waits for them.
func (p *Proxy) Close() error {
	err := p.ln.Close()
	p.mu.Lock()
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
	return err
}

func (p *Proxy) accept() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.wg.Go(func() { p.serve(client) })
	}
}

func (p *Proxy) track(c net.Conn, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if on {
		p.conns[c] = true
	} else {
		delete(p.conns, c)
	}
}

func (p *Proxy) add(f func(c *Counts)) {
	p.mu.Lock()
	f(&p.c)
	p.mu.Unlock()
}

func (p *Proxy) serve(client net.Conn) {
	defer client.Close()
	server, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer server.Close()
	p.track(client, true)
	p.track(server, true)
	defer p.track(client, false)
	defer p.track(server, false)
	p.add(func(c *Counts) { c.Connections++ })

	cr, sr := bufio.NewReader(client), bufio.NewReader(server)
	counted, err := startup(cr, server, sr, client)
	if err != nil {
		return
	}
	if !counted {
		p.add(func(c *Counts) { c.Uncounted++ })
		raw(client, server, cr, sr)
		return
	}
	done := make(chan struct{}, 2)
	go func() { p.fromClient(cr, server); done <- struct{}{} }()
	go func() { p.fromServer(sr, client); done <- struct{}{} }()
	<-done
	_ = client.Close()
	_ = server.Close()
	<-done
}

// Startup request codes (the protocol version field of an untyped message).
const (
	codeSSL     = 80877103
	codeGSSENC  = 80877104
	codeCancel  = 80877102
	codeProto3  = 3 << 16
	maxStartup  = 10000
	startupHead = 8
)

// startup forwards the untyped messages before the typed protocol: TLS and
// GSS requests (refused ones loop to the next request) and the startup
// message. counted is false when the rest must be forwarded unread.
func startup(cr *bufio.Reader, server net.Conn, sr *bufio.Reader, client net.Conn) (counted bool, err error) {
	for {
		head, err := cr.Peek(startupHead)
		if err != nil {
			return false, err
		}
		n := int(binary.BigEndian.Uint32(head[:4]))
		code := binary.BigEndian.Uint32(head[4:])
		if n < startupHead || n > maxStartup {
			return false, nil // not a startup this proxy knows (direct TLS)
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(cr, msg); err != nil {
			return false, err
		}
		if _, err := server.Write(msg); err != nil {
			return false, err
		}
		switch code {
		case codeSSL, codeGSSENC:
			b, err := sr.ReadByte()
			if err != nil {
				return false, err
			}
			if _, err := client.Write([]byte{b}); err != nil {
				return false, err
			}
			if b != 'N' {
				return false, nil // encrypted from here on
			}
		case codeCancel:
			return false, nil
		default:
			return code>>16 == codeProto3>>16, nil
		}
	}
}

// raw copies both ways until either side closes.
func raw(client, server net.Conn, cr, sr io.Reader) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(server, cr); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, sr); done <- struct{}{} }()
	<-done
	_ = client.Close()
	_ = server.Close()
	<-done
}

// relay forwards typed messages from r to w, calling see on each. It
// flushes once r has nothing buffered, so messages the sender wrote
// together leave together.
func relay(r *bufio.Reader, w io.Writer, see func(typ byte, body []byte)) {
	bw := bufio.NewWriterSize(w, 64<<10)
	head := make([]byte, 5)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint32(head[1:])) - 4
		if n < 0 {
			return
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		see(head[0], body)
		if _, err := bw.Write(head); err != nil {
			return
		}
		if _, err := bw.Write(body); err != nil {
			return
		}
		if r.Buffered() == 0 && bw.Flush() != nil {
			return
		}
	}
}

func (p *Proxy) fromServer(r *bufio.Reader, client io.Writer) {
	started := false // the first ReadyForQuery ends the startup
	relay(r, client, func(typ byte, _ []byte) {
		if typ != 'Z' {
			return
		}
		if started {
			p.add(func(c *Counts) { c.RoundTrips++ })
		}
		started = true
	})
}

func (p *Proxy) fromClient(r *bufio.Reader, server io.Writer) {
	s := session{stmts: map[string]string{}, portals: map[string]string{}}
	relay(r, server, func(typ byte, body []byte) {
		if q, ok := s.see(typ, body); ok {
			p.statement(q)
		}
	})
}

func (p *Proxy) statement(q string) {
	switch kind(q) {
	case begin:
		p.add(func(c *Counts) { c.Transactions++ })
	case plain:
		key := fold(q)
		p.add(func(c *Counts) { c.Statements++; c.ByQuery[key]++ })
	}
}

// session is one connection's prepared statements and portals by name.
type session struct {
	stmts   map[string]string // statement name -> query
	portals map[string]string // portal name -> query
}

// see records Parse, Bind and Close, and returns the query a Query or
// Execute message runs.
func (s *session) see(typ byte, body []byte) (string, bool) {
	switch typ {
	case 'Q':
		return cstrings(body, 1)[0], true
	case 'P': // statement name, query
		f := cstrings(body, 2)
		s.stmts[f[0]] = f[1]
	case 'B': // portal name, statement name
		f := cstrings(body, 2)
		s.portals[f[0]] = s.stmts[f[1]]
	case 'E': // portal name
		return s.portals[cstrings(body, 1)[0]], true
	case 'C': // 'S' or 'P', name
		if len(body) > 0 {
			name := cstrings(body[1:], 1)[0]
			if body[0] == 'S' {
				delete(s.stmts, name)
			} else {
				delete(s.portals, name)
			}
		}
	}
	return "", false
}

// cstrings reads the first n NUL-terminated strings of body; missing ones
// are empty.
func cstrings(body []byte, n int) []string {
	out := make([]string, n)
	for i := range out {
		j := bytes.IndexByte(body, 0)
		if j < 0 {
			out[i] = string(body)
			break
		}
		out[i], body = string(body[:j]), body[j+1:]
	}
	return out
}

type stmtKind int

const (
	plain   stmtKind = iota
	begin            // opens a transaction
	control          // ends one, or a savepoint
	empty            // nothing to run: a ping
)

// kind classifies q by its first keyword after comments.
func kind(q string) stmtKind {
	q = stripComments(q)
	word, _, _ := strings.Cut(strings.TrimLeft(q, " \t\r\n;("), " ")
	word = strings.ToUpper(strings.TrimRight(word, ";\r\n\t"))
	switch word {
	case "":
		return empty
	case "BEGIN", "START":
		return begin
	case "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE":
		return control
	}
	return plain
}

func stripComments(q string) string {
	for {
		q = strings.TrimLeft(q, " \t\r\n")
		switch {
		case strings.HasPrefix(q, "--"):
			_, rest, ok := strings.Cut(q, "\n")
			if !ok {
				return ""
			}
			q = rest
		case strings.HasPrefix(q, "/*"):
			_, rest, ok := strings.Cut(q, "*/")
			if !ok {
				return ""
			}
			q = rest
		default:
			return q
		}
	}
}

func fold(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 120 {
		q = q[:120]
	}
	return q
}
