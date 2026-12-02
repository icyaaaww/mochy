package stream

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/runevent"
)

// ImageSigner signs a GET of the run owner's stored image key.
type ImageSigner func(ctx context.Context, key string) (string, error)

// signed is ev with each image a run shows (runevent.SignImages) signed
// into a GET. An image_content that cannot be signed is dropped (ok false),
// as the old encoder skipped an image without a URL; a metadata image keeps
// no url.
func (e *encoder) signed(ev runevent.Event) (runevent.Event, bool, error) {
	out, ok, err := runevent.SignImages(ev, e.sign)
	if err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	return out, ok, nil
}
