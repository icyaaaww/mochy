package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

const (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
	// handshakeTimeout bounds each handshake message.
	handshakeTimeout = 15 * time.Second
	// readTimeout is how long the client waits for any message, a ping
	// included, before it takes the connection for dead.
	readTimeout  = 45 * time.Second
	writeTimeout = 30 * time.Second
	// stopBudget bounds Ctrl-C's report of the stopped commands.
	stopBudget = 10 * time.Second
)

// client runs the calls of one paired machine. Calls and commands outlive
// connections: a dropped connection stops nothing, and the Executor sends
// what is not acked on the next one.
type client struct {
	cfg      *config
	key      ed25519.PrivateKey
	exec     *hostexec.Executor
	logger   *slog.Logger
	dialer   *websocket.Dialer
	hostname string
	shell    string
	workDir  string // the root of the commands' world, reported in the hello

	stopOnce sync.Once
	stopped  chan struct{}
}

func newClient(ctx context.Context, cfg *config, key ed25519.PrivateKey, workDir string, logger *slog.Logger) (*client, error) {
	dir, err := configDir()
	if err != nil {
		return nil, err
	}
	sh := hostexec.DiscoverShell()
	env, err := hostexec.LoginEnv(ctx, sh, os.Environ())
	if err != nil {
		logger.Warn("login shell environment unavailable; commands get this process's environment", "err", err)
	}
	x, err := hostexec.New(hostexec.Config{Dir: filepath.Join(dir, stateDir), Root: workDir, Shell: sh, Env: env, Log: logger, LogCalls: true, Clock: wallclock.Clock{}})
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	return &client{
		cfg: cfg, key: key, exec: x, logger: logger, hostname: hostname, shell: x.Shell(), workDir: workDir,
		dialer:  &websocket.Dialer{HandshakeTimeout: handshakeTimeout, Proxy: http.ProxyFromEnvironment},
		stopped: make(chan struct{}),
	}, nil
}

// stateDir holds the commands' records and output under the config dir.
const stateDir = "exec"

// run keeps a connection open, reconnecting with jittered exponential
// backoff, until ctx ends or the server closes for a reason reconnecting
// cannot fix. Either way every command is stopped before it returns.
func (c *client) run(ctx context.Context) error {
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), stopBudget)
		defer cancel()
		c.stop(sctx)
	}()
	backoff := minBackoff
	for {
		start := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errRevoked) || errors.Is(err, errReplaced) || errors.Is(err, errProtocol) {
			return err
		}
		if time.Since(start) > time.Minute {
			backoff = minBackoff // was healthy for a while
		}
		wait := jitter(backoff)
		c.logger.Warn("disconnected; reconnecting", "in", wait.Round(time.Millisecond), "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// stop stops every command and cancels every call, then waits within ctx
// for the attached connection to take their ends; later calls wait for
// the first.
func (c *client) stop(ctx context.Context) {
	c.stopOnce.Do(func() {
		c.exec.Shutdown(ctx)
		close(c.stopped)
	})
	<-c.stopped
}

// jitter spreads reconnects over [d/2, d] so clients dropped together by a
// server restart do not all come back in the same instant.
func jitter(d time.Duration) time.Duration {
	return d/2 + rand.N(d/2+1)
}

// closeError maps a close code to what the client does next.
func closeError(code proto.CloseCode) error {
	switch code {
	case proto.CloseRevoked:
		return errRevoked
	case proto.CloseReplaced:
		return errReplaced
	case proto.CloseProtocol:
		return errProtocol
	}
	return fmt.Errorf("server closed the connection: %s", code)
}

// session runs one connection: the handshake, then the server's calls
// until it drops. When ctx ends while connected, the commands are stopped
// and their ends reported on it before it closes.
func (c *client) session(ctx context.Context) error {
	ws, _, err := c.dialer.DialContext(ctx, wsURL(c.cfg.Server, proto.PathConnect), nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	ws.SetReadLimit(proto.MinMessageBytes) // until the server says its limit
	w, err := c.handshake(ws)
	if err != nil {
		return err
	}
	c.logger.Info("connected", "server", c.cfg.Server)
	ws.SetPingHandler(func(data string) error {
		_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(writeTimeout))
	})
	out := newOutbox(ws)
	defer out.close()
	c.exec.Attach(w.Epoch, w.Version, out.chunk)
	defer c.exec.Detach(w.Epoch)

	ended := make(chan struct{})
	defer close(ended)
	go func() {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), stopBudget)
			c.stop(sctx) // the stopped commands report back first
			cancel()
			out.push(proto.Message{Type: proto.TypeClose, Close: &proto.Close{Code: proto.CloseReconnect, Reason: "client stopped"}})
			out.flush(time.Second)
			_ = ws.Close()
		case <-ended:
		}
	}()
	for {
		m, err := readMessage(ws, readTimeout)
		if err != nil {
			return err
		}
		switch m.Type {
		case proto.TypeCall:
			c.exec.Call(*m.Call)
		case proto.TypeCancel:
			c.exec.Cancel(m.Cancel.ID)
		case proto.TypeAck:
			c.exec.Ack(w.Epoch, *m.Ack)
		case proto.TypeClose:
			return closeError(m.Close.Code)
		default:
			return fmt.Errorf("unexpected message %q", m.Type)
		}
	}
}

// handshake answers the server's challenge with the signed hello and
// returns the welcome.
func (c *client) handshake(ws *websocket.Conn) (proto.Welcome, error) {
	m, err := readMessage(ws, handshakeTimeout)
	switch {
	case errors.Is(err, proto.ErrMalformed), errors.Is(err, proto.ErrVersion):
		return proto.Welcome{}, fmt.Errorf("%w: %v", errProtocol, err)
	case err != nil:
		return proto.Welcome{}, fmt.Errorf("read challenge: %w", err)
	case m.Type == proto.TypeClose:
		return proto.Welcome{}, closeError(m.Close.Code)
	case m.Type != proto.TypeChallenge || len(m.Challenge.Nonce) < 16:
		return proto.Welcome{}, errors.New("server sent no challenge")
	}
	ch := m.Challenge
	v, err := domain.Negotiate(domain.ProtocolVersion(proto.Current),
		domain.Supported{Min: domain.ProtocolVersion(ch.Min), Max: domain.ProtocolVersion(ch.Max)})
	if err != nil {
		return proto.Welcome{}, errProtocol
	}
	hello := proto.Hello{
		MachineID: c.cfg.MachineID, Version: proto.Version(v),
		Capabilities: proto.Capabilities{Exec: true, FS: true, Process: true, HTTPRelay: true, Preview: true, OS: runtime.GOOS, Arch: runtime.GOARCH},
		Meta: proto.Meta{Hostname: c.hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, DaemonVersion: version,
			WorkDir: filepath.ToSlash(c.workDir), Shell: c.shell},
		Open: c.exec.Open(),
		Sig:  ed25519.Sign(c.key, domain.HelloSigningBytes(ch.Nonce, kernel.MachineID(c.cfg.MachineID), v)),
	}
	if err := writeMessage(ws, proto.Message{Type: proto.TypeHello, Hello: &hello}); err != nil {
		return proto.Welcome{}, err
	}
	m, err = readMessage(ws, handshakeTimeout)
	switch {
	case err != nil:
		return proto.Welcome{}, fmt.Errorf("read handshake reply: %w", err)
	case m.Type == proto.TypeClose:
		return proto.Welcome{}, closeError(m.Close.Code)
	case m.Type != proto.TypeWelcome:
		return proto.Welcome{}, errors.New("unexpected handshake reply")
	case m.Welcome.MaxMessageBytes < proto.MinMessageBytes:
		// Also refuses 0: there is no "unlimited".
		return proto.Welcome{}, fmt.Errorf("server announced a %d byte message limit, below the %d byte minimum; the server is misconfigured",
			m.Welcome.MaxMessageBytes, proto.MinMessageBytes)
	}
	ws.SetReadLimit(m.Welcome.MaxMessageBytes)
	return *m.Welcome, nil
}

func readMessage(ws *websocket.Conn, timeout time.Duration) (proto.Message, error) {
	_ = ws.SetReadDeadline(time.Now().Add(timeout))
	typ, data, err := ws.ReadMessage()
	if err != nil {
		return proto.Message{}, err
	}
	if typ != websocket.TextMessage {
		return proto.Message{}, fmt.Errorf("%w: binary message", proto.ErrMalformed)
	}
	return proto.Unmarshal(data)
}

func writeMessage(ws *websocket.Conn, m proto.Message) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	_ = ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return ws.WriteMessage(websocket.TextMessage, b)
}

// outbox writes the session's messages in order on one goroutine: the
// Executor hands chunks over with its lock held, so they must not wait on
// the network.
type outbox struct {
	ws    *websocket.Conn
	mu    sync.Mutex
	queue []proto.Message
	more  chan struct{}
	idle  chan struct{} // closed and replaced whenever the queue empties
	done  chan struct{}
	once  sync.Once
}

func newOutbox(ws *websocket.Conn) *outbox {
	o := &outbox{ws: ws, more: make(chan struct{}, 1), idle: make(chan struct{}), done: make(chan struct{})}
	go o.loop()
	return o
}

func (o *outbox) chunk(ch proto.Chunk) { o.push(proto.Message{Type: proto.TypeChunk, Chunk: &ch}) }

func (o *outbox) push(m proto.Message) {
	o.mu.Lock()
	o.queue = append(o.queue, m)
	o.mu.Unlock()
	select {
	case o.more <- struct{}{}:
	default:
	}
}

func (o *outbox) loop() {
	for {
		o.mu.Lock()
		if len(o.queue) == 0 {
			close(o.idle)
			o.idle = make(chan struct{})
			o.mu.Unlock()
			select {
			case <-o.more:
				continue
			case <-o.done:
				return
			}
		}
		m := o.queue[0]
		o.queue = o.queue[1:]
		o.mu.Unlock()
		if writeMessage(o.ws, m) != nil {
			_ = o.ws.Close() // the read loop ends the session; the Executor resends
			return
		}
	}
}

// flush waits up to d for the queue to empty.
func (o *outbox) flush(d time.Duration) {
	o.mu.Lock()
	empty, idle := len(o.queue) == 0, o.idle
	o.mu.Unlock()
	if empty {
		return
	}
	select {
	case <-idle:
	case <-time.After(d):
	}
}

func (o *outbox) close() { o.once.Do(func() { close(o.done) }) }
