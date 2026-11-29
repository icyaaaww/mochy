package sse

import (
	"encoding/json"
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

const imageContentName = "image_content"

// signCustom signs mochy-blob:<key> URLs inside image_content and
// tool_result_metadata.images. An image_content whose blob cannot be signed
// is dropped (ok false); a metadata image drops its url field.
func (e *encoder) signCustom(ev runevent.Event) (runevent.Event, bool, error) {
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

// signInboxEntry signs any stored image references in entry.Files into
// fetchable URLs while keeping inline data URLs intact.
func (e *encoder) signInboxEntry(entry runevent.InboxEntry) runevent.InboxEntry {
	if e.silent || e.sign == nil || len(entry.Files) == 0 {
		return entry
	}
	out := make([]string, 0, len(entry.Files))
	for _, f := range entry.Files {
		if _, key, data, ok := inboxdomain.ParseFile(f); ok {
			if data != "" {
				out = append(out, f)
				continue
			}
			if key != "" {
				if u, err := e.sign(key); err == nil && u != "" {
					out = append(out, u)
				}
				continue
			}
		}
		if key, ok := msg.BlobKey(f); ok {
			if u, err := e.sign(key); err == nil && u != "" {
				out = append(out, u)
			}
			continue
		}
		out = append(out, f)
	}
	entry.Files = out
	return entry
}
