//go:build darwin || linux || windows

package hostexec

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// spawn starts r through a shim (see shimEnv) and returns once the shim
// has started the command and written meta.json, or why it could not;
// e.pmu is held.
func (e *Executor) spawn(w worldRec, rec string, r StartReq) (*live, error) {
	argv, err := e.argv(r.Argv, r.Script, r.Shell)
	if err != nil {
		return nil, err
	}
	dir := resolveIn(w.Root, r.Dir)
	env := commandEnv(e.env, r.Env)
	path, err := lookPath(argv[0], env, dir)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	spec, err := json.Marshal(shimSpec{Path: path, Argv: argv, Dir: dir, Env: env, Stdin: r.Stdin, TTY: r.TTY, Rows: r.Rows, Cols: r.Cols, Keep: r.Keep})
	if err != nil {
		return nil, err
	}
	shim := exec.Command(self)
	shim.Env = []string{shimEnv + "=" + rec, shimBootEnv + "=" + e.boot}
	shim.Stdin = strings.NewReader(string(spec))
	detach(shim) // the Executor's exit, terminal or signals do not reach the shim
	ready, err := startShim(shim)
	if err != nil {
		return nil, err
	}
	defer ready.Close()
	msg, err := io.ReadAll(ready)
	if err == nil && len(msg) > 0 {
		err = errors.New(string(msg))
	}
	if err != nil {
		_ = shim.Wait()
		return nil, err
	}
	if _, ok := readMeta(rec); !ok {
		_ = shim.Wait()
		return nil, fmt.Errorf("shim exited before starting the command")
	}
	l := &live{done: make(chan struct{})}
	go e.supervise(rec, l, shim)
	return l, nil
}
