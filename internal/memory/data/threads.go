package data

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/store"
)

// newSource is a session's memory source id: a random UUID, the form
// citations name sources by.
func newSource() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

const threadCols = `owner, branch, source, mode, delegate, context`

func scanThread(sc interface{ Scan(...any) error }) (app.Thread, error) {
	var (
		t   app.Thread
		ctx *string
	)
	if err := sc.Scan(&t.Owner, &t.Branch, &t.Source, &t.Mode, &t.Delegate, &ctx); err != nil {
		return t, err
	}
	if ctx != nil {
		t.Context = []string{}
		if err := json.Unmarshal([]byte(*ctx), &t.Context); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (r state) thread(where string, args ...any) (app.Thread, bool, error) {
	t, err := scanThread(r.q().QueryRow(`SELECT `+threadCols+` FROM memory_threads WHERE `+where, args...))
	if errors.Is(err, store.ErrNotFound) {
		return app.Thread{}, false, nil
	}
	return t, err == nil, wrap("read thread", err)
}

func (r state) Thread(o kernel.OwnerID, b kernel.BranchID) (app.Thread, bool, error) {
	return r.thread(`owner = ? AND branch = ?`, string(o), string(b))
}

func (r state) ThreadBySource(o kernel.OwnerID, source string) (app.Thread, bool, error) {
	return r.thread(`owner = ? AND source = ?`, string(o), source)
}

func contextJSON(c []string) (any, error) {
	if c == nil {
		return nil, nil
	}
	b, err := json.Marshal(c)
	return string(b), err
}

func (r state) AddThread(t app.Thread) (app.Thread, error) {
	c, err := contextJSON(t.Context)
	if err != nil {
		return t, err
	}
	if _, err := r.q().Exec(`INSERT INTO memory_threads (`+threadCols+`) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		string(t.Owner), string(t.Branch), newSource(), t.Mode, t.Delegate, c); err != nil {
		return t, wrap("add thread", err)
	}
	got, _, err := r.Thread(t.Owner, t.Branch)
	return got, err
}

// PinContext fixes the context unless one is pinned: the first writer
// wins.
func (r state) PinContext(o kernel.OwnerID, b kernel.BranchID, fragments []string) (app.Thread, error) {
	if fragments == nil {
		fragments = []string{}
	}
	c, err := contextJSON(fragments)
	if err != nil {
		return app.Thread{}, err
	}
	if _, err := r.q().Exec(`UPDATE memory_threads SET context = COALESCE(context, ?) WHERE owner = ? AND branch = ?`, c, string(o), string(b)); err != nil {
		return app.Thread{}, wrap("pin context", err)
	}
	got, _, err := r.Thread(o, b)
	return got, err
}

func (r state) Pollute(o kernel.OwnerID, b kernel.BranchID) error {
	_, err := r.q().Exec(`UPDATE memory_threads SET mode = ? WHERE owner = ? AND branch = ?`, app.ModePolluted, string(o), string(b))
	return wrap("pollute thread", err)
}

func (r state) SaveRun(run kernel.RunID, o kernel.OwnerID, u app.RunUse) (app.RunUse, error) {
	b, err := json.Marshal(u)
	if err != nil {
		return u, err
	}
	if _, err := r.q().Exec(`INSERT INTO memory_runs (run, owner, use_json) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, string(run), string(o), string(b)); err != nil {
		return u, wrap("save run", err)
	}
	got, _, err := r.Run(run)
	return got, err
}

func (r state) Run(run kernel.RunID) (app.RunUse, bool, error) {
	var raw string
	err := r.q().QueryRow(`SELECT use_json FROM memory_runs WHERE run = ?`, string(run)).Scan(&raw)
	if errors.Is(err, store.ErrNotFound) {
		return app.RunUse{}, false, nil
	}
	if err != nil {
		return app.RunUse{}, false, wrap("read run", err)
	}
	var u app.RunUse
	return u, true, wrap("decode run", json.Unmarshal([]byte(raw), &u))
}
