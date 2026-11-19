package chat

import (
	"context"
	"io"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/kernel"
)

// imageStore stores a chat image by content and signs the stream's
// images (kit.Files).
type imageStore interface {
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
	Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
}
