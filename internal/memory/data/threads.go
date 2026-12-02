package data

import (
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/store"
)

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

func (r state) Thread(o kernel.OwnerID, b kernel.BranchID) (app.Thread, bool, error) {
	t, err := scanThread(r.q().QueryRow(`SELECT `+threadCols+` FROM memory_threads WHERE owner = ? AND branch = ?`, string(o), string(b)))
	if errors.Is(err, store.ErrNotFound) {
		return app.Thread{}, false, nil
	}
	return t, err == nil, wrap("read thread", err)
}

func (r state) ListLegacyThreads(o kernel.OwnerID) ([]app.Thread, error) {
	rows, err := r.q().Query(`SELECT `+threadCols+` FROM memory_threads WHERE owner = ? ORDER BY branch ASC`, string(o))
	if err != nil {
		return nil, wrap("list legacy threads", err)
	}
	defer rows.Close()
	var out []app.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, wrap("scan legacy thread", err)
		}
		out = append(out, t)
	}
	return out, wrap("list legacy threads", rows.Err())
}

func contextJSON(c []string) (any, error) {
	if c == nil {
		return nil, nil
	}
	b, err := json.Marshal(c)
	return string(b), err
}

func (r state) Pollute(o kernel.OwnerID, b kernel.BranchID) error {
	_, err := r.q().Exec(`UPDATE memory_threads SET mode = ? WHERE owner = ? AND branch = ?`, app.ModePolluted, string(o), string(b))
	return wrap("pollute thread", err)
}
