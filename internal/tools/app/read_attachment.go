package app

import (
	"context"
	"errors"
	"fmt"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/toolrt"
)

// maxStoredImageBytes bounds an attachment image Read reads into memory to
// fit it, aligned with files/domain.MaxFitSourceBytes (32 MiB).
const maxStoredImageBytes = filesdomain.MaxFitSourceBytes

// readAttachment is Read of attachment:/<node>/<n>: the image the reference
// names on the caller's branch, fitted and stored as a copy. The copy names
// the root original, the reference itself or, when that is already a copy,
// its original, so every copy of one picture leads back to the same one.
func readAttachment(ctx context.Context, images ImageStore, conv ConversationImages, sc toolrt.Scope, display string, at resourceuri.AttachmentRef) (fileOutput, error) {
	if conv == nil || images == nil {
		return fileOutput{}, errNoImageStore
	}
	img, err := conv.ResolveAttachment(ctx, sc.Owner, sc.Branch, at.Node, at.Index)
	switch {
	case errors.Is(err, convapp.ErrAttachmentNotImage):
		return fileOutput{}, fmt.Errorf("%s is a file attachment; Read takes only image attachments for now", display)
	case errors.Is(err, convapp.ErrImageNotFound):
		return fileOutput{}, fmt.Errorf("%s is not an image on this conversation branch", display)
	case err != nil:
		return fileOutput{}, err
	}
	raw, _, err := images.ReadBounded(ctx, sc.Owner, img.Key, maxStoredImageBytes)
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge):
		return fileOutput{}, fmt.Errorf("read %s: %w", display, errImageTooLarge(maxStoredImageBytes))
	case err != nil:
		return fileOutput{}, fmt.Errorf("read %s: %w", display, err)
	}
	out, err := fitAndStoreImage(ctx, images, sc.Owner, display, raw)
	if err != nil {
		return fileOutput{}, err
	}
	root := at
	if !img.SourceRef.IsZero() {
		root = img.SourceRef
	}
	msg.SetToolSourceRef(out.image, root)
	return out, nil
}

// errImageTooLarge refuses an image over limit bytes.
func errImageTooLarge(limit int64) error {
	return fmt.Errorf("image exceeds maximum readable size of %s", formatBytes(limit))
}
