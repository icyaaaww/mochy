package stream

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

// ImageSigner signs a GET of the run owner's stored image key.
type ImageSigner func(ctx context.Context, key string) (string, error)

// imageContentName is the loop's image_content: {messageId, mime_type,
// url}, url a blob reference the old client cannot load.
const imageContentName = "image_content"

// signed is ev with each stored image URL replaced by a signed GET:
// image_content's url and every tool_result_metadata image's. An
// image_content that cannot be signed is dropped (ok false), as the old
// encoder skipped an image without a URL; a metadata image keeps no url.
func (e *encoder) signed(ev runevent.Event) (runevent.Event, bool, error) {
	if e.sign == nil || ev.Name != imageContentName && ev.Name != runevent.ToolResultMetadataName {
		return ev, true, nil
	}
	var v map[string]any
	if err := json.Unmarshal(ev.Value, &v); err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	changed := false
	if ev.Name == imageContentName {
		if changed = e.signURL(v); changed && v["url"] == nil {
			return ev, false, nil
		}
	} else if images, ok := v["images"].([]any); ok {
		for _, img := range images {
			if m, ok := img.(map[string]any); ok && e.signURL(m) {
				changed = true
			}
		}
	}
	if !changed {
		return ev, true, nil
	}
	out, err := runevent.NewCustom(ev.Name, v)
	out.ContentAt, out.PreviousContentAt = ev.ContentAt, ev.PreviousContentAt
	return out, err == nil, err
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
