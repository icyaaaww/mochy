package wire

import (
	"sync"

	"github.com/mochyai/mochy/internal/blob/localfs"
	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
)

// testBlobs opens one localfs store per directory, as cmd/server does, and
// reuses it: localfs locks its root, and a test may assemble twice on one
// plan. Each directory is a test's TempDir, removed with the test.
var testBlobs = struct {
	mu sync.Mutex
	by map[string]app.BlobProvider
}{by: map[string]app.BlobProvider{}}

func openTestBlob(cfg hostdomain.RawConfig) (app.BlobProvider, error) {
	testBlobs.mu.Lock()
	defer testBlobs.mu.Unlock()
	if bp, ok := testBlobs.by[cfg.BlobDir]; ok {
		return bp, nil
	}
	s, err := localfs.New(localfs.Config{Root: cfg.BlobDir, BaseURL: app.BlobPath})
	if err != nil {
		return app.BlobProvider{}, err
	}
	bp := app.BlobProvider{Store: s, Handler: s.Handler()}
	testBlobs.by[cfg.BlobDir] = bp
	return bp, nil
}

var testBlobKinds = map[hostdomain.BlobKind]func(hostdomain.RawConfig) (app.BlobProvider, error){
	hostdomain.BlobLocalFS: openTestBlob,
}
