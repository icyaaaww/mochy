package app_test

import (
	"context"
	"io"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/app"
)

// fakeFiles is a space that is only read, by owner and path; the other
// CloudSpace methods are left nil, so a test that reaches them fails loudly.
type fakeFiles struct {
	app.CloudSpace
	files map[string]string
}

func (f fakeFiles) Read(_ context.Context, o kernel.OwnerID, p filesdomain.Path, _, _ int64) (filesdomain.EntryView, io.ReadCloser, error) {
	body, ok := f.files[string(o)+"/"+p.String()]
	if !ok {
		return filesdomain.EntryView{}, nil, filesdomain.ErrNotFound
	}
	return filesdomain.EntryView{Path: p, MediaType: "text/plain", Size: int64(len(body))}, io.NopCloser(strings.NewReader(body)), nil
}
