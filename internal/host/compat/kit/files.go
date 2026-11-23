package kit

import (
	"context"
	"io"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// MaxUploadBytes bounds one user upload, as the old file handler's
// maxUploadSize; wire gives files the same limit.
const MaxUploadBytes = 100 << 20

// Files is the files use cases behind the old upload routes, chat image
// parts and the signed image URLs of history and the stream; wire builds
// it on files/app. A key the caller may not name is
// filesdomain.ErrForbiddenKey, one text for every reason.
type Files interface {
	// Presign declares one chat attachment and signs its PUT. The
	// attachment commits when its key is first used.
	Presign(ctx context.Context, owner kernel.OwnerID, d filesdomain.Declared) (filesapp.Presigned, error)
	// PresignNamed reserves a named chat attachment without size or SHA-256
	// and signs its PUT; it commits when its key is first used.
	PresignNamed(ctx context.Context, owner kernel.OwnerID, dir, name, mediaType string) (filesapp.Presigned, error)
	// Upload stores a whole upload as a new committed attachment.
	Upload(ctx context.Context, r filesapp.UploadRequest) (filesapp.ObjectMeta, error)
	// PutImage stores a chat image by content: the same bytes of one owner
	// give the same key, so a replayed request names the same message.
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
	// Sign is a signed GET of the owner's attachment key, reused for most
	// of its life.
	Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
}
