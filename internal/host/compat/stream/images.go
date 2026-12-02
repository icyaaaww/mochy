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
// as the old encoder skipped an image without a URL: an old client opens a
// reply body for every image_content before it looks for a URL, so one
// without a URL would show an empty reply. A metadata image keeps its
// identity with no url; old clients skip an image they cannot show there.
func (e *encoder) signed(ev runevent.Event) (runevent.Event, bool, error) {
	out, ok, err := runevent.SignImages(ev, e.sign)
	if err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	return out, ok, nil
}

// shownRemnantImages are a round_remnant's images signed
// (runevent.SignRemnantImages), less those left without a URL: the old
// encoder replayed only an image it could show, and each replays as an
// image_content (signed).
func shownRemnantImages(in []runevent.RemnantImage, sign func(string) (string, error)) []runevent.RemnantImage {
	var out []runevent.RemnantImage
	for _, img := range runevent.SignRemnantImages(in, sign) {
		if img.URL != "" {
			out = append(out, img)
		}
	}
	return out
}
