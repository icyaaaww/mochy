package stream

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

// ImageSigner signs a GET of the run owner's stored image key.
type ImageSigner func(ctx context.Context, key string) (string, error)

// signed is ev with each image a run shows (runevent.EditImages) signed
// into a GET. An image_content that cannot be signed is dropped (ok false),
// as the old encoder skipped an image without a URL; a metadata image keeps
// no url.
func (e *encoder) signed(ev runevent.Event) (runevent.Event, bool, error) {
	if e.sign == nil {
		return ev, true, nil
	}
	lost := false
	out, _, err := runevent.EditImages(ev, func(img map[string]any) bool {
		if !e.signURL(img) {
			return false
		}
		lost = lost || img["url"] == nil
		return true
	})
	if err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	if lost && ev.Name == runevent.ImageContentName {
		return ev, false, nil
	}
	return out, true, nil
}

// signURL replaces m's blob url by its signed GET, or removes it when
// signing fails; it reports whether m held a blob url.
func (e *encoder) signURL(m map[string]any) bool {
	u, _ := m["url"].(string)
	key, ok := msg.BlobKey(u)
	if !ok {
		return false
	}
	if s, err := e.sign(key); err == nil {
		m["url"] = s
	} else {
		delete(m, "url")
	}
	return true
}
