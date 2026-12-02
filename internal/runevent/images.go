package runevent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// editImages rewrites each image object in an image_content or
// tool_result_metadata event. Each image object holds the stored image's
// internal blob key, which no client may read: each stream that encodes
// these events signs it through SignImages. edit changes one image object
// in place and reports whether it did.
//
// Any other event comes back as it is, undecoded. The value is decoded
// keeping a tool's own numbers exact, and ev comes back re-encoded, its
// other fields kept, only when edit changed an image (changed true). A
// value that does not decode as a single JSON value is an error.
func editImages(ev Event, edit func(img map[string]any) bool) (out Event, changed bool, err error) {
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

// SignImages signs each image object in an image_content or
// tool_result_metadata event into a fetchable URL. A non-empty "key" is
// removed and replaced by a signed "url" (or dropped if signing fails). A
// legacy keyless image whose "url" is not fetchable (not http(s)://, data:,
// or a root-relative path) also has its "url" stripped so internal references
// never leak to clients. When an image_content loses its image, ok is false
// and the frame is skipped; when sign is nil, ev passes through unchanged.
func SignImages(ev Event, sign func(key string) (string, error)) (out Event, ok bool, err error) {
	if sign == nil {
		return ev, true, nil
	}
	lost := false
	out, _, err = editImages(ev, func(img map[string]any) bool {
		if key, ok := img["key"].(string); ok && key != "" {
			delete(img, "key")
			if s, err := sign(key); err == nil && s != "" {
				img["url"] = s
			} else {
				delete(img, "url")
				lost = true
			}
			return true
		}
		if u, ok := img["url"].(string); ok && u != "" && !isFetchableURL(u) {
			delete(img, "url")
			lost = true
			return true
		}
		return false
	})
	if err != nil {
		return ev, false, err
	}
	if lost && ev.Name == ImageContentName {
		return ev, false, nil
	}
	return out, true, nil
}

func isFetchableURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") ||
		strings.HasPrefix(u, "/") || strings.HasPrefix(u, "data:")
}
