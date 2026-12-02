package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// errNoImageStore: without the cloud space a Read image has nowhere to be
// stored, and history never holds bytes.
var errNoImageStore = errors.New("images cannot be read here: the cloud space is not available")

// readWorldImage fits an image to the limits and stores it through files
// before it is returned, so the model, the display and the store hold the
// same compressed copy (memory-1#82). The result is the summary text and
// the image as a blob reference; the file state lets a later Write
// overwrite it.
func readWorldImage(ctx context.Context, images ImageStore, sc toolrt.Scope, f worldFile, b []byte, v execenv.Version) (
	fileOutput, *tool.FileState, error) {
	return readImageBytes(ctx, images, sc, f.t.DisplayPath, f.state(v), b)
}

func readImageBytes(ctx context.Context, images ImageStore, sc toolrt.Scope, display string, state *tool.FileState, b []byte) (
	fileOutput, *tool.FileState, error) {
	if err := checkImage(display, b); err != nil {
		return fileOutput{}, nil, err
	}
	img, orig, err := fitImage(b)
	if err != nil {
		return fileOutput{}, nil, err
	}
	if images == nil {
		return fileOutput{}, nil, errNoImageStore
	}
	key, err := images.PutImage(ctx, sc.Owner, img.mime, bytes.NewReader(img.data))
	if err != nil {
		return fileOutput{}, nil, fmt.Errorf("store image: %w", err)
	}
	part := msg.ToolImagePart(key, img.mime)
	out := fileOutput{
		text:  imageSummary(display, img, orig, int64(len(b))),
		image: &part,
	}
	return out, state, nil
}
