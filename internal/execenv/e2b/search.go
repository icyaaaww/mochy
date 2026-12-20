package e2b

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/fsearch"
	"github.com/mochyai/mochy/internal/execenv/sandboxhelper"
)

var _ execenv.Searcher = fsys{}

// Grep searches files inside the E2B microVM via rg (cached per sandbox),
// falling back to staged mochy-helper grep. Returns an explicit error if
// neither rg nor mochy-helper is available.
func (f fsys) Grep(ctx context.Context, q execenv.GrepQuery) (execenv.GrepResult, error) {
	if q.Pattern == "" {
		return execenv.GrepResult{}, errors.New("pattern is required")
	}
	conn, err := f.w.p.connFor(ctx, f.w.id)
	if err != nil {
		return execenv.GrepResult{}, err
	}
	root, _, err := f.w.p.probe(ctx, conn)
	if err != nil {
		return execenv.GrepResult{}, err
	}
	fq, err := sandboxhelper.BuildGrepQuery(root, q)
	if err != nil {
		return execenv.GrepResult{}, err
	}

	s := f.w.p.stateOf(f.w.id)
	return s.search.Search(func() ([]byte, []byte, int, bool, error) {

		args := append([]string{"--no-messages"}, fsearch.RgArgs(fq)...)
		r, err := f.w.p.execRun(ctx, conn, root, "rg", args, nil, sandboxhelper.MaxGrepOutput)
		return r.stdout, r.stderr, r.code, r.truncated, err
	}, func() (execenv.GrepResult, error) { return f.grepWithHelper(ctx, conn, fq) })
}

func (f fsys) grepWithHelper(ctx context.Context, conn sandboxConn, fq fsearch.Query) (execenv.GrepResult, error) {
	hasHelper, err := f.w.p.ensureHelper(ctx, conn)
	if err != nil {
		return execenv.GrepResult{}, err
	}
	if !hasHelper {
		return execenv.GrepResult{}, errors.New("e2b: neither rg nor mochy-helper is available in sandbox")
	}
	reqBytes, err := json.Marshal(sandboxhelper.GrepRequest{Query: fq, MaxBytes: sandboxhelper.MaxGrepOutput})
	if err != nil {
		return execenv.GrepResult{}, err
	}
	r, err := f.w.p.execRun(ctx, conn, fq.Dir, sandboxhelper.HelperBinPath, []string{"grep"}, reqBytes, sandboxhelper.MaxGrepJSONRead)
	if err != nil {
		if isExecNotFound(err) {
			return execenv.GrepResult{}, errors.New("e2b: neither rg nor mochy-helper is available in sandbox")
		}
		return execenv.GrepResult{}, err
	}
	if r.code == 127 || r.code == 126 {
		return execenv.GrepResult{}, errors.New("e2b: neither rg nor mochy-helper is available in sandbox")
	}
	return sandboxhelper.DecodeGrepResponse(r.stdout, r.stderr, r.code)
}

func isExecNotFound(err error) bool {
	return err != nil && sandboxhelper.IsExecNotFoundMsg(err.Error())
}
