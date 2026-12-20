package e2b

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
)

var processEnv = []string{"TERM=dumb", "NO_COLOR=1", "PAGER=cat", "GIT_PAGER=cat", "GH_PAGER=cat", "LANG=C.UTF-8"}

const (
	pendingLimit = 15 * time.Second
	maxRead      = 1 << 20
)

type world struct {
	p   *Provider
	id  string
	ref execenv.Ref
}

func (w *world) Capabilities() execenv.Capabilities {
	return execenv.Capabilities{FS: true, Process: true}
}
func (w *world) FS() execenv.FS           { return fsys{w} }
func (w *world) Process() execenv.Process { return procs{w} }
func (w *world) Ref() execenv.Ref         { return w.ref }

type procs struct{ w *world }

type ttyKey struct{ sid, rec string }

type ttyProc struct {
	p       *Provider
	pr      procs
	key     execenv.StartKey
	conn    sandboxConn
	pid     uint32
	stream  *envdStream
	cancel  context.CancelFunc
	max     int
	mu      sync.Mutex
	out     []byte
	eof     bool
	exit    *execenv.Exit
	changed chan struct{}
	closed  bool
}

func rec(key execenv.StartKey) string {
	sum := sha256.Sum256([]byte(key))
	return recBase + "/" + hex.EncodeToString(sum[:16])
}

func mergeEnvMap(base, extra []string) map[string]string {
	m := make(map[string]string, len(base)+len(extra))
	for _, kv := range append(append([]string(nil), base...), extra...) {
		name, val, ok := strings.Cut(kv, "=")
		if ok && name != "" {
			m[name] = val
		}
	}
	return m
}

func (pr procs) argv(ctx context.Context, conn sandboxConn, c execenv.Cmd) ([]string, string, error) {
	workDir, shell, err := pr.w.p.probe(ctx, conn)
	if err != nil {
		return nil, "", err
	}
	switch {
	case len(c.Argv) > 0 && c.Script == "":
		return c.Argv, workDir, nil
	case len(c.Argv) > 0 || c.Script == "":
		return nil, "", errors.New("e2b: a command is exactly one of Argv and Script")
	}
	if c.Shell != "" {
		shell = c.Shell
	}
	if shell == "" {
		return nil, "", fmt.Errorf("%w: the sandbox has no shell for a script", execenv.ErrUnsupported)
	}
	return []string{shell, "-c", c.Script}, workDir, nil
}

func (pr procs) Start(ctx context.Context, key execenv.StartKey, c execenv.Cmd) error {
	p := pr.w.p
	if len(c.Stdin) > execenv.MaxStdin || c.TTY && len(c.Stdin) > 0 {
		return fmt.Errorf("e2b: stdin is %d bytes, over %d or on a terminal", len(c.Stdin), execenv.MaxStdin)
	}
	if c.Keep < 0 || c.TTY && c.Keep > 0 {
		return fmt.Errorf("e2b: keep %d is negative or on a terminal", c.Keep)
	}
	conn, err := p.connFor(ctx, pr.w.id)
	if err != nil {
		return err
	}
	argv, workDir, err := pr.argv(ctx, conn, c)
	if err != nil {
		return err
	}
	dir := c.Dir
	if dir == "" {
		dir = workDir
	} else if !strings.HasPrefix(dir, "/") {
		dir = workDir + "/" + dir
	}
	r := rec(key)
	var in []byte
	if c.Stdin != nil {
		in = c.Stdin
	}
	claim, err := p.sh(ctx, conn, claimScript, in, r, boolFlag(c.TTY), boolFlag(c.Stdin != nil),
		strconv.FormatInt(c.Keep, 10), strconv.FormatInt(execenv.SegmentSize(c.Keep), 10))
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(claim.stdout)) {
	case "dup":
		return nil
	case "new":
	default:
		return fmt.Errorf("e2b: claim %s: %s", key, bytes.TrimSpace(claim.stderr))
	}

	req := envdStartReq{
		Process: envdProcessConfig{
			Cmd:  "/bin/sh",
			Args: append([]string{"-c", runnerScript, "mochy-runner", r, rootScript}, argv...),
			Envs: mergeEnvMap(processEnv, c.Env),
			Cwd:  dir,
		},
		Tag: string(key),
	}
	if c.TTY {
		req.PTY = &envdPTY{Size: envdPTYSize{Cols: 200, Rows: 50}}
		return p.startTTY(ctx, conn, pr, key, r, req)
	}

	// Detached start: open stream, wait for StartEvent{PID}, then close stream
	// so the process continues running independently in the microVM.
	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stream, err := p.envdOpenStream(startCtx, conn, "/process.Process/Start", req)
	if err != nil {
		return p.failStart(ctx, conn, r, err)
	}
	var pid uint32
	for {
		ev, err := stream.Next()
		if err != nil {
			stream.Close()
			if errors.Is(err, io.EOF) && pid != 0 {
				break
			}
			return p.failStart(ctx, conn, r, err)
		}
		if ev.Start != nil {
			pid = ev.Start.PID
			break
		}
		if ev.End != nil {
			break
		}
	}
	stream.Close()
	if pid != 0 {
		if _, err := p.sh(ctx, conn, setExecScript, nil, r, strconv.FormatUint(uint64(pid), 10)); err != nil {
			p.log.DebugContext(ctx, "e2b: setExecScript failed", "key", key, "err", err)
		}
	}
	return nil
}

func (p *Provider) failStart(ctx context.Context, conn sandboxConn, r string, cause error) error {
	if errors.Is(cause, execenv.ErrUnavailable) || errors.Is(cause, execenv.ErrNotFound) || ctx.Err() != nil {
		return cause
	}
	if _, err := p.sh(ctx, conn, failScript, nil, r, "e2b: "+cause.Error()); err != nil {
		return err
	}
	return nil
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (p *Provider) startTTY(ctx context.Context, conn sandboxConn, pr procs, key execenv.StartKey, r string, req envdStartReq) error {
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stream, err := p.envdOpenStream(streamCtx, conn, "/process.Process/Start", req)
	if err != nil {
		cancel()
		return p.failStart(ctx, conn, r, err)
	}
	var pid uint32
	for {
		ev, err := stream.Next()
		if err != nil {
			stream.Close()
			cancel()
			return p.failStart(ctx, conn, r, err)
		}
		if ev.Start != nil {
			pid = ev.Start.PID
			break
		}
	}
	tp := &ttyProc{
		p:       p,
		pr:      pr,
		key:     key,
		conn:    conn,
		pid:     pid,
		stream:  stream,
		cancel:  cancel,
		max:     p.cfg.MaxOutputBytes,
		changed: make(chan struct{}),
	}
	p.mu.Lock()
	p.ttys[ttyKey{conn.sandboxID, r}] = tp
	p.mu.Unlock()
	go tp.pump()
	return nil
}

// pump drains the PTY stream, keeping at most t.max bytes in memory so the
// remote process never blocks on a full PTY. Real exit codes are read from the
// runner's seal file on clean stream end, while non-EOF transport errors mark
// the process Lost instead of reporting exit code 0.
func (t *ttyProc) pump() {
	defer func() {
		if r := recover(); r != nil {
			t.finishLost()
		}
	}()
	for {
		ev, err := t.stream.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				t.markEOF()
				return
			}
			t.mu.Lock()
			wasClosed := t.closed
			t.mu.Unlock()
			if wasClosed {
				t.markEOF()
				return
			}
			t.finishLost()
			return
		}
		if ev.Data != nil {
			var chunk []byte
			var derr error
			if ev.Data.PTY != "" {
				chunk, derr = base64.StdEncoding.DecodeString(ev.Data.PTY)
			} else if ev.Data.Stdout != "" {
				chunk, derr = base64.StdEncoding.DecodeString(ev.Data.Stdout)
			}
			if derr != nil {
				t.p.log.Warn("e2b: process chunk base64 decode failed", "sandbox", t.conn.sandboxID, "err", derr)
			}
			if len(chunk) > 0 {
				t.mu.Lock()
				if keep := min(len(chunk), t.max-len(t.out)); keep > 0 {
					t.out = append(t.out, chunk[:keep]...)
				}
				close(t.changed)
				t.changed = make(chan struct{})
				t.mu.Unlock()
			}
		}
		if ev.End != nil {
			t.markEOF()
			return
		}
	}
}

func (t *ttyProc) markEOF() {
	t.mu.Lock()
	t.eof = true
	close(t.changed)
	t.changed = make(chan struct{})
	t.mu.Unlock()
	t.stream.Close()
	t.cancel()
}

func (t *ttyProc) finishLost() {
	t.mu.Lock()
	t.eof = true
	if t.exit == nil {
		ex := execenv.Exit{Lost: true}
		t.exit = &ex
	}
	close(t.changed)
	t.changed = make(chan struct{})
	t.mu.Unlock()
	t.stream.Close()
	t.cancel()
}

func (t *ttyProc) close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	t.cancel()
	t.stream.Close()
}

func (t *ttyProc) read(ctx context.Context, off int64, maxBytes int) (execenv.Chunk, error) {
	for {
		t.mu.Lock()
		n, eof, changed := int64(len(t.out)), t.eof, t.changed
		if off > n {
			t.mu.Unlock()
			return execenv.Chunk{}, fmt.Errorf("e2b: read offset %d past %d", off, n)
		}
		var data []byte
		if off < n {
			end := min(off+int64(maxBytes), n)
			data = append([]byte(nil), t.out[off:end]...)
		}
		t.mu.Unlock()
		c := execenv.Chunk{Data: data, Next: off + int64(len(data))}
		if eof && c.Next == n {
			ex, err := t.wait(ctx)
			if err != nil {
				return execenv.Chunk{}, err
			}
			c.Exit = &ex
		}
		if len(c.Data) > 0 || c.Exit != nil {
			return c, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return execenv.Chunk{}, ctx.Err()
		}
	}
}

func (t *ttyProc) wait(ctx context.Context) (execenv.Exit, error) {
	for {
		t.mu.Lock()
		eof, changed, exit := t.eof, t.changed, t.exit
		t.mu.Unlock()
		if exit != nil {
			return *exit, nil
		}
		if eof {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return execenv.Exit{}, ctx.Err()
		}
	}
	x, err := t.pr.waitSeal(ctx, t.key)
	if err != nil {
		return execenv.Exit{}, err
	}
	ex := x.exit()
	t.mu.Lock()
	t.exit = &ex
	t.mu.Unlock()
	return ex, nil
}

func (t *ttyProc) write(ctx context.Context, data []byte) error {
	t.mu.Lock()
	exited := t.eof || t.exit != nil || t.closed
	t.mu.Unlock()
	if exited {
		return nil
	}
	t.p.touchTTL(ctx, t.conn.sandboxID)
	return t.p.envdSendInput(ctx, t.conn, t.pid, nil, data)
}

func (p *Provider) tty(sid, r string) *ttyProc {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ttys[ttyKey{sid, r}]
}

func (p *Provider) dropTTY(sid, r string) {
	p.mu.Lock()
	t := p.ttys[ttyKey{sid, r}]
	delete(p.ttys, ttyKey{sid, r})
	p.mu.Unlock()
	if t != nil {
		t.close()
	}
}

func (pr procs) pollWait(ctx context.Context) (time.Duration, bool) {
	wait := 2 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		left := dl.Sub(pr.w.p.clock.Now()) - 150*time.Millisecond
		if left < 20*time.Millisecond {
			return 0, false
		}
		wait = min(wait, left)
	}
	return wait, true
}

type polled struct {
	kind string
	code int
	size int64
	from int64
	data []byte
}

func (x polled) sealed() bool { return x.kind == "x" || x.kind == "l" || x.kind == "a" }

func (x polled) exit() execenv.Exit {
	switch x.kind {
	case "l":
		return execenv.Exit{Lost: true}
	case "a":
		return execenv.Exit{Aborted: true}
	default:
		return exitFromCode(x.code)
	}
}

func exitFromCode(code int) execenv.Exit {
	if code > 128 && code < 192 {
		return execenv.Exit{Code: -1, Signal: signalName(code - 128)}
	}
	return execenv.Exit{Code: code}
}

func (pr procs) poll(ctx context.Context, key execenv.StartKey, off int64, maxBytes int, wait time.Duration) (polled, error) {
	conn, err := pr.w.p.connFor(ctx, pr.w.id)
	if err != nil {
		return polled{}, err
	}
	r, err := pr.w.p.sh(ctx, conn, pollScript, nil,
		rec(key),
		strconv.FormatInt(off, 10),
		strconv.Itoa(maxBytes),
		strconv.FormatInt(wait.Milliseconds(), 10),
		strconv.FormatInt(int64(pendingLimit/time.Second), 10))
	if err != nil {
		return polled{}, err
	}
	if r.code != 0 {
		return polled{}, fmt.Errorf("e2b: poll %s: %s", key, bytes.TrimSpace(r.stderr))
	}
	line, body, _ := bytes.Cut(r.stdout, []byte{'\n'})
	fields := strings.Fields(string(line))
	if len(fields) == 0 {
		return polled{}, fmt.Errorf("e2b: empty poll reply for %s", key)
	}
	switch fields[0] {
	case "gone":
		return polled{}, fmt.Errorf("%w: key %s", execenv.ErrNotFound, key)
	case "bad":
		return polled{}, fmt.Errorf("e2b: read offset %d past %s", off, strings.Join(fields[1:], " "))
	}
	if len(fields) < 6 {
		return polled{}, fmt.Errorf("e2b: malformed poll header %q", line)
	}
	code, err1 := strconv.Atoi(fields[1])
	size, err2 := strconv.ParseInt(fields[2], 10, 64)
	n, err3 := strconv.Atoi(fields[4])
	from, err4 := strconv.ParseInt(fields[5], 10, 64)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return polled{}, fmt.Errorf("e2b: malformed poll header %q: %w", line, err)
	}
	if len(body) > n {
		body = body[:n]
	}
	return polled{kind: fields[0], code: code, size: size, from: from, data: body}, nil
}

func (pr procs) Read(ctx context.Context, key execenv.StartKey, off int64, maxBytes int) (execenv.Chunk, error) {
	if off < 0 || maxBytes <= 0 {
		return execenv.Chunk{}, fmt.Errorf("e2b: read off %d max %d", off, maxBytes)
	}
	if t := pr.w.p.tty(pr.w.id, rec(key)); t != nil {
		return t.read(ctx, off, maxBytes)
	}
	maxBytes = min(maxBytes, maxRead)
	for {
		wait, ok := pr.pollWait(ctx)
		if !ok {
			<-ctx.Done()
			return execenv.Chunk{}, ctx.Err()
		}
		x, err := pr.poll(ctx, key, off, maxBytes, wait)
		if err != nil {
			return execenv.Chunk{}, err
		}
		c := execenv.Chunk{Data: x.data, Next: x.from + int64(len(x.data))}
		if x.sealed() && c.Next == x.size {
			e := x.exit()
			c.Exit = &e
		}
		if len(c.Data) > 0 || c.Exit != nil {
			return c, nil
		}
		if err := ctx.Err(); err != nil {
			return execenv.Chunk{}, err
		}
	}
}

func (pr procs) Wait(ctx context.Context, key execenv.StartKey) (execenv.Exit, error) {
	if t := pr.w.p.tty(pr.w.id, rec(key)); t != nil {
		return t.wait(ctx)
	}
	x, err := pr.waitSeal(ctx, key)
	if err != nil {
		return execenv.Exit{}, err
	}
	return x.exit(), nil
}

func (pr procs) waitSeal(ctx context.Context, key execenv.StartKey) (polled, error) {
	for {
		wait, ok := pr.pollWait(ctx)
		if !ok {
			<-ctx.Done()
			return polled{}, ctx.Err()
		}
		x, err := pr.poll(ctx, key, 0, 0, wait)
		if err != nil {
			return polled{}, err
		}
		if x.sealed() {
			return x, nil
		}
		if err := ctx.Err(); err != nil {
			return polled{}, err
		}
	}
}

func (pr procs) Kill(ctx context.Context, key execenv.StartKey, grace time.Duration) error {
	conn, err := pr.w.p.connFor(ctx, pr.w.id)
	if err != nil {
		return err
	}
	tenths := strconv.Itoa(int((grace + 99*time.Millisecond) / (100 * time.Millisecond)))
	r, err := pr.w.p.sh(ctx, conn, killScript, nil, rec(key), "100", tenths)
	if err != nil {
		return err
	}
	switch out := strings.TrimSpace(string(r.stdout)); out {
	case "fenced", "done":
		return nil
	case "killed", "none":
		_, err := pr.Wait(ctx, key)
		return err
	default:
		return fmt.Errorf("e2b: kill %s: %q %s", key, out, bytes.TrimSpace(r.stderr))
	}
}

func (pr procs) Release(ctx context.Context, key execenv.StartKey) error {
	conn, err := pr.w.p.connFor(ctx, pr.w.id)
	if err != nil {
		return err
	}
	r, err := pr.w.p.sh(ctx, conn, releaseScript, nil, rec(key))
	if err != nil {
		return err
	}
	if out := string(r.stdout); !strings.Contains(out, "released") && !strings.Contains(out, "gone") {
		return fmt.Errorf("e2b: release %s: %q %s", key, out, bytes.TrimSpace(r.stderr))
	}
	pr.w.p.dropTTY(pr.w.id, rec(key))
	return nil
}

func (pr procs) Write(ctx context.Context, key execenv.StartKey, data []byte) error {
	if t := pr.w.p.tty(pr.w.id, rec(key)); t != nil {
		return t.write(ctx, data)
	}
	conn, err := pr.w.p.connFor(ctx, pr.w.id)
	if err != nil {
		return err
	}
	r, err := pr.w.p.sh(ctx, conn, stdinScript, nil, rec(key))
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(r.stdout)) {
	case "gone":
		return fmt.Errorf("%w: key %s", execenv.ErrNotFound, key)
	case "sealed":
		return nil
	case "pipe":
		return execenv.ErrStdinClosed
	default:
		return fmt.Errorf("%w: terminal of %s is held by another process", execenv.ErrUnavailable, key)
	}
}

func (pr procs) Interrupt(ctx context.Context, key execenv.StartKey) error {
	if t := pr.w.p.tty(pr.w.id, rec(key)); t != nil {
		return t.write(ctx, []byte{0x03})
	}
	conn, err := pr.w.p.connFor(ctx, pr.w.id)
	if err != nil {
		return err
	}
	r, err := pr.w.p.sh(ctx, conn, interruptScript, nil, rec(key), "20")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(r.stdout)) == "gone" {
		return fmt.Errorf("%w: key %s", execenv.ErrNotFound, key)
	}
	return nil
}

var linuxSignals = map[int]string{1: "HUP", 2: "INT", 3: "QUIT", 4: "ILL", 5: "TRAP", 6: "ABRT", 7: "BUS", 8: "FPE",
	9: "KILL", 10: "USR1", 11: "SEGV", 12: "USR2", 13: "PIPE", 14: "ALRM", 15: "TERM", 16: "STKFLT", 17: "CHLD",
	18: "CONT", 19: "STOP", 20: "TSTP", 21: "TTIN", 22: "TTOU", 23: "URG", 24: "XCPU", 25: "XFSZ", 26: "VTALRM",
	27: "PROF", 28: "WINCH", 29: "IO", 30: "PWR", 31: "SYS"}

func signalName(n int) string {
	if s, ok := linuxSignals[n]; ok {
		return s
	}
	return strconv.Itoa(n)
}
