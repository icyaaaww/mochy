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
	"github.com/mochyai/mochy/internal/tools/domain"
)

// maxStoredImageBytes bounds an attachment image Read reads into memory to
// fit it, aligned with files/domain.MaxFitSourceBytes (32 MiB).
const maxStoredImageBytes = filesdomain.MaxFitSourceBytes

// readAttachment is Read of attachment:/<node>/<n>: the image the reference
// names on the caller's branch, fitted and stored as a copy. The copy names
// the root original, the reference itself or, when that is already a copy,
// its original, so every copy of one picture leads back to the same one.
func readAttachment(ctx context.Context, images ImageStore, conv ConversationImages, sc toolrt.Scope, display string, at resourceuri.AttachmentRef, canPull bool) (fileOutput, error) {
	if conv == nil || images == nil {
		return fileOutput{}, errNoImageStore
	}
	pullSuffix := ""
	if canPull {
		pullSuffix = fmt.Sprintf("; use %s(path=%q) to pull the original file into your environment and crop or resize it", domain.ToolCloudPull, display)
	}
	img, err := conv.ResolveAttachment(ctx, sc.Owner, sc.Branch, at.Node, at.Index)
	switch {
	case errors.Is(err, convapp.ErrAttachmentNotImage):
		if canPull {
			return fileOutput{}, fmt.Errorf("%s is a file attachment; Read takes only image attachments for now (use %s(path=%q) to pull it into your environment)", display, domain.ToolCloudPull, display)
		}
		return fileOutput{}, fmt.Errorf("%s is a file attachment; Read takes only image attachments for now", display)
	case errors.Is(err, convapp.ErrImageNotFound):
		return fileOutput{}, fmt.Errorf("%s is not an image on this conversation branch", display)
	case err != nil:
		return fileOutput{}, err
	}
	raw, _, err := images.ReadBounded(ctx, sc.Owner, img.Key, maxStoredImageBytes)
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge):
		return fileOutput{}, &readFitError{
			msg:   fmt.Sprintf("read %s: %s%s", display, errImageTooLarge(maxStoredImageBytes), pullSuffix),
			cause: err,
		}
	case err != nil:
		return fileOutput{}, fmt.Errorf("read %s: %w", display, err)
	}
	out, err := fitAndStoreImage(ctx, images, sc.Owner, display, raw)
	if err != nil {
		if canPull && filesdomain.IsFitLimitError(err) {
			return fileOutput{}, &readFitError{msg: err.Error() + pullSuffix, cause: err}
		}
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
