package docker

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
)

// polled is one poll of a record.
type polled struct {
	kind byte // x, l, a sealed; r more output; w nothing new
	code int
	size int64
	exec string
	from int64 // where data starts: past off when off was rotated away
	data []byte
}

func (x polled) sealed() bool { return x.kind == 'x' || x.kind == 'l' || x.kind == 'a' }

func (x polled) exit() execenv.Exit {
	switch x.kind {
	case 'l':
		return execenv.Exit{Lost: true}
	case 'a':
		return execenv.Exit{Aborted: true}
	}
	return exitOf(x.code)
}

// exitOf reads a shell's exit status: above 128 it is a signal's 128+N,
// as the old runner's exit codes were.
func exitOf(code int) execenv.Exit {
	if code > 128 && code <= 128+64 {
		return execenv.Exit{Code: -1, Signal: signalName(code - 128)}
	}
	return execenv.Exit{Code: code}
}

// poll reads key's record from off, waiting up to wait for something new.
func (pr procs) poll(ctx context.Context, key execenv.StartKey, off int64, max int, wait time.Duration) (polled, error) {
	r, err := pr.w.p.sh(ctx, pr.w.id, pollScript, nil, rec(key), strconv.FormatInt(off, 10), strconv.Itoa(max),
		strconv.FormatInt(wait.Milliseconds(), 10), strconv.Itoa(int(pendingLimit/time.Second)))
	if err != nil {
		return polled{}, err
	}
	head, data, _ := bytes.Cut(r.stdout, []byte("\n"))
	f := strings.Fields(string(head))
	switch {
	case len(f) == 1 && f[0] == "gone":
		return polled{}, fmt.Errorf("%w: key %s", execenv.ErrNotFound, key)
	case len(f) == 2 && f[0] == "bad":
		return polled{}, fmt.Errorf("docker: read %s at %d past %s bytes", key, off, f[1])
	case len(f) != 6 || len(f[0]) != 1:
		return polled{}, fmt.Errorf("docker: poll %s: %q %s", key, head, bytes.TrimSpace(r.stderr))
	}
	x := polled{kind: f[0][0], exec: f[3], data: data}
	x.code, _ = strconv.Atoi(f[1])
	x.size, _ = strconv.ParseInt(f[2], 10, 64)
	if n, _ := strconv.Atoi(f[4]); n != len(data) {
		return polled{}, fmt.Errorf("docker: poll %s: %d bytes, header says %d", key, len(data), n)
	}
	if x.from, err = strconv.ParseInt(f[5], 10, 64); err != nil || x.from < off {
		return polled{}, fmt.Errorf("docker: poll %s at %d: data from %q", key, off, f[5])
	}
	return x, nil
}
