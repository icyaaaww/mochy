package runevent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// EditImages rewrites each image object in an image_content or
// tool_result_metadata event. Each image object's url is the stored image's
// internal blob reference, which no client may read: each stream that
// encodes these events passes edit to rewrite it. edit changes one image
// object in place and reports whether it did.
//
// Any other event comes back as it is, undecoded. The value is decoded
// keeping a tool's own numbers exact, and ev comes back re-encoded, its
// other fields kept, only when edit changed an image (changed true). A
// value that does not decode as a single JSON value is an error.
func EditImages(ev Event, edit func(img map[string]any) bool) (out Event, changed bool, err error) {
	if ev.Type != Custom || ev.Name != ImageContentName && ev.Name != ToolResultMetadataName {
		return ev, false, nil
	}
	var v map[string]any
	dec := json.NewDecoder(bytes.NewReader(ev.Value))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return ev, false, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			err = errors.New("trailing data after JSON value")
		}
		return ev, false, err
	}
	if v == nil {
		return ev, false, nil
	}
	if ev.Name == ImageContentName {
		changed = edit(v)
	} else if images, ok := v["images"].([]any); ok {
		for _, img := range images {
			if m, ok := img.(map[string]any); ok && edit(m) {
				changed = true
			}
		}
	}
	if !changed {
		return ev, false, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ev, false, err
	}
	out = ev
	out.Value = b
	return out, true, nil
}
