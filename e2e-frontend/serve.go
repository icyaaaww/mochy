package main

import (
	"context"
	"fmt"
	"path/filepath"
)

// serve starts one stack on the cached build and waits for a signal: the
// same server and upstream a run uses, for looking at by hand.
func serve(ctx context.Context, o options) error {
	bin, _, err := backend(ctx, o)
	if err != nil {
		return err
	}
	st, err := startStack(ctx, o, bin, filepath.Join(o.Cache, "serve"), filepath.Join(o.UICache, "dist"))
	if err != nil {
		return err
	}
	defer st.close()
	fmt.Printf("E2E_BASE=%s E2E_CONTROL=%s E2E_MODE=%s logs=%v\n", st.url(), st.control.URL(), o.Mode, st.logs())
	<-ctx.Done()
	return nil
}
