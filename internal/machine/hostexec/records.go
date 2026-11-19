//go:build darwin || linux || windows

package hostexec

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// A process record is <world>/procs/<hash(StartKey)>/: the directory is the
// claim (mkdir), out holds the merged output, meta.json the command's
// group and the shim that runs it, exit.json the sealed exit with the
// output size at the seal, which the shim writes. A terminal's record has
// the input fifo in as well (on Windows a named pipe instead). On Windows
// PGID is the leader's pid and, with Start, names the job that holds the
// command's tree.
type meta struct {
	PGID int `json:"pgid"`
	// Start and ShimStart are the start times of the group leader and of
	// the shim (procStart), so a pid reused by another process is not
	// taken for theirs.
	Start     string `json:"start,omitempty"`
	Shim      int    `json:"shim,omitempty"`
	ShimStart string `json:"shim_start,omitempty"`
	TTY       bool   `json:"tty,omitempty"`
	Boot      string `json:"boot"`
}

// stop is what a stop sends a command's group: TERM, KILL or INT where
// there are signals; Windows has none, and every stop ends the job.
type stop int

const (
	stopTerm stop = iota
	stopKill
	stopInt
)

// shimAlive reports whether m's shim still runs, so exit.json is still to
// come.
func (m meta) shimAlive() bool {
	at, ok := procStart(m.Shim)
	return m.Shim > 0 && ok && at == m.ShimStart
}

type exitRec struct {
	Exit
	Size int64 `json:"size"`
}

// live is a shim this Executor started; done closes once it is reaped.
type live struct {
	done chan struct{}
}

func (e *Executor) recDir(w worldRec, key string) string {
	return filepath.Join(e.worldDir(w.Key), "procs", hashName(key))
}

// readRecord reads a record's file whole.
func readRecord(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func readMeta(rec string) (meta, bool) {
	var m meta
	b, err := readRecord(filepath.Join(rec, "meta.json"))
	if err != nil || json.Unmarshal(b, &m) != nil {
		return m, false
	}
	return m, true
}

func readExit(rec string) (exitRec, bool, error) {
	var x exitRec
	b, err := readRecord(filepath.Join(rec, "exit.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return x, false, nil
	}
	if err != nil {
		return x, false, err
	}
	return x, true, json.Unmarshal(b, &x)
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

func outSize(rec string) (int64, error) {
	fi, err := os.Stat(filepath.Join(rec, "out"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// state returns the sealed exit of rec, or ok=false while it runs. A
// record whose shim is gone without sealing it (killed, or of another
// boot) is sealed Lost here; e.pmu must be held.
func (e *Executor) state(rec string) (x exitRec, sealed bool, err error) {
	if x, ok, err := readExit(rec); err != nil || ok {
		return x, ok, err
	}
	if e.live[rec] != nil {
		return exitRec{}, false, nil
	}
	if m, ok := readMeta(rec); ok && m.Boot == e.boot && m.shimAlive() {
		return exitRec{}, false, nil // started by an earlier Executor
	}
	if x, ok, err := readExit(rec); err != nil || ok {
		return x, ok, err // sealed as its shim exited
	}
	size, err := outSize(rec)
	if err != nil {
		return exitRec{}, false, err
	}
	x = exitRec{Exit: Exit{Lost: true}, Size: size}
	if err := writeJSON(filepath.Join(rec, "exit.json"), x); err != nil {
		return exitRec{}, false, err
	}
	return x, true, nil
}

// notify wakes every long poll.
func (e *Executor) notify() {
	e.cmu.Lock()
	close(e.changed)
	e.changed = make(chan struct{})
	e.cmu.Unlock()
}

func (e *Executor) changes() <-chan struct{} {
	e.cmu.Lock()
	defer e.cmu.Unlock()
	return e.changed
}
