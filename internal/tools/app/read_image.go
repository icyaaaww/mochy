package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
)

// errNoImageStore: without the cloud space a Read image has nowhere to be
// stored, and history never holds bytes.
var errNoImageStore = errors.New("images cannot be read here: the cloud space is not available")

// fitAndStoreImage fits raw to the limits and stores it through files
// before it is returned, so the model, the display and the store hold the
// same compressed copy. The result is the summary text and the image as a
// blob reference.
func fitAndStoreImage(ctx context.Context, images ImageStore, owner kernel.OwnerID, display string, raw []byte) (fileOutput, error) {
	if err := checkImage(display, raw); err != nil {
		return fileOutput{}, err
	}
	img, orig, err := fitImage(raw)
	if err != nil {
		return fileOutput{}, err
	}
	if images == nil {
		return fileOutput{}, errNoImageStore
	}
	key, err := images.PutImage(ctx, owner, img.mime, bytes.NewReader(img.data))
	if err != nil {
		return fileOutput{}, fmt.Errorf("store image: %w", err)
	}
	part := msg.ToolImagePart(key, img.mime)
	return fileOutput{text: imageSummary(display, img, orig, int64(len(raw))), image: &part}, nil
}

// readBounded reads r whole, failing with tooLarge past limit bytes rather
// than holding more of it.
func readBounded(r io.Reader, limit int64, tooLarge error) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, tooLarge
	}
	return b, nil
}
